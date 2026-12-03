package main

// palace_recall.go — Gormlin-native; nothing ported. The composition root's one
// construction of the Palace recall pipeline and the whiff pipeline that reads
// it, shared by the windowed path (window_normal.go) and the headless path
// (headless.go) so both own the same shape rather than two drifting copies.
//
// It is composition only. Every algorithm lives in internal/palace under
// the recall contract (the arms, the fusion, the gate) and
// the tool-face contract (whiff admission); nothing
// here decides a floor, a quota or a stage order. What this file decides is what
// gets wired to what, once:
//
//   - the ProjectionSource is the real Store, so recall reads published Palace
//     snapshots through the seam and nothing else;
//   - the query embedder is the Store's own configured embedding path, so a
//     recall scans the cohort the operator's configuration pins and a
//     configuration failure degrades the call rather than inventing a vector;
//   - the authority stage and the stage-2 derived exclusion are the SAME
//     AuthorityProjection instance (one owner holds both halves, and
//     authority_projection_exclusion.go is that projection's own method), so the
//     exclusion the arms run under and the authority stage that runs after them
//     read one graph. They were nil until phase 2's authority projections landed;
//     they are not nil now, which is the observable change at this seam;
//   - the whiff pipeline reads that recall service, the same Store as its
//     projection source, and the Store's embedder for segmentation.
//
// This pipeline is the tool face's hook (no turn routing reaches it). Chat
// turns whiff through palace_turn_context.go instead, over every database the
// turn's routing names plus the profile's extra databases (gormlin_bugs:532).
//
// Whiff scope is the configured default database, named explicitly. Every scope
// is explicit and the recall contract forbids enumerating the catalog,
// so the face whiffs from the one database the configuration names and no other.
// `palace.profiles` is the later multi-database selection and is
// owned by the configuration authority, not by this file; when it lands, the
// profile's databases replace this one name here and nowhere else.
//
// Cross-turn whiff habituation is deliberately NOT owned here.
// WhiffHabituationStage keeps one record per (prompt shape, database, memory id)
// with no prune, so a process-lived instance would grow without bound for the
// lifetime of the host. The window the tool-face contract actually names — a
// 20-minute per-session habituation window keyed session plus database plus
// memory id — is the face's own sessionHabituation record
// (internal/toolface/whiff_render.go), which is bounded by live sessions,
// opportunistically pruned and lost on restart by design. Leaving the pipeline's
// stage nil gives within-prompt suppression only, which is what the pipeline
// needs, and leaves the cross-turn window with exactly one bounded owner.

import (
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacerecall "github.com/jeffpierce/gormlin/internal/tools/palacerecall"
)

// palaceRecallWiring is what one Palace store owes its readers: the recall
// service the bridge query, the agent tool and Admin › Memory › Memory Bank all
// answer from, and the whiff pipeline the tool face's hook reads. A zero value is
// a valid unwired state — no Palace store, therefore no recall and no whiff — and
// every field is nil-safe at its consumer.
type palaceRecallWiring struct {
	Service   *palacestore.RecallService
	Authority *palacestore.AuthorityProjection
	Whiff     *palacestore.WhiffPipeline
}

// composePalaceRecall builds the recall and whiff services over one open Palace
// store. defaultDatabase is the explicitly named database the whiff channel
// reads; an empty name yields a whiff pipeline over no databases, which produces
// silence rather than guessing at a catalog.
func composePalaceRecall(palace *palacestore.Store, defaultDatabase string, log *slog.Logger) palaceRecallWiring {
	if palace == nil {
		return palaceRecallWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	authority := palacestore.NewAuthorityProjection(palace, log)
	service := palacestore.NewRecallService(palace, palacestore.NewStoreRecallEmbedder(palace),
		authority, authority, log)
	var databases []string
	if defaultDatabase != "" {
		databases = []string{defaultDatabase}
	}
	whiff := palacestore.NewWhiffPipeline(palacestore.WhiffPipelineConfig{
		Recall:    service,
		Source:    palace,
		Embedder:  palacestore.NewStoreWhiffEmbedder(palace),
		Databases: databases,
		Log:       log,
	})
	log.Info("palace recall receipt", "module", string(seam.ModulePalaceRecall), "receipt", true,
		"stage", "recall-wiring", "projection", service.ProjectionName(),
		"authority_stage", true, "authority_exclusion", true, "embedder", "store-configured",
		"whiff_databases", len(whiff.Databases()))
	return palaceRecallWiring{Service: service, Authority: authority, Whiff: whiff}
}

// whiffService is the tool face's hook dependency, or nil when no Palace store
// was opened. It is typed as the interface the face declares rather than the
// concrete pipeline, because a typed nil pointer in an interface reads as "a
// whiff service is wired" and would turn every hook call into a panic.
func (w palaceRecallWiring) whiffService() toolface.WhiffService {
	if w.Whiff == nil {
		return nil
	}
	return w.Whiff
}

// recallService is the palace_recall family's dependency, or nil when no Palace
// store was opened. Same reason whiffService exists and the same failure it
// avoids: Service is a *palacestore.RecallService, so assigning it straight into
// an interface field would produce a non-nil interface holding a nil pointer,
// MountFamilies would report the family available, and the first tools/call would
// panic instead of the face reporting palace_recall unavailable.
func (w palaceRecallWiring) recallService() seam.PalaceRecallService {
	if w.Service == nil {
		return nil
	}
	return w.Service
}

// registerRecallTool mounts the palace_recall agent tool on one registry.
// The recall contract names "the palace_recall agent tool" as a
// consumer beside the bridge query and the loopback face; its absence was the
// reason that contract stayed open (no internal/tools/palacerecall package).
//
// It lives here, beside the one construction of the service, for the same reason
// palace_crosslink.go mounts its own families: a registration made anywhere else
// could only be made before or after the service exists, and one of those two
// mounts the family nil. A nil registry (the headless path has no agent registry
// of its own) registers nothing and is not a failure — that path reaches the same
// family through toolface.FamilyDeps.Recall instead.
//
// The receipt is emitted here rather than promised by the caller, and it reports
// the two facts separately: whether a service existed and whether a registration
// actually happened. "The tool is in the binary" and "this host's agent registry
// can call it" are different facts and only the second one is worth a receipt.
func (w palaceRecallWiring) registerRecallTool(registry *tools.Registry, log *slog.Logger) bool {
	if log == nil {
		log = slog.Default()
	}
	service := w.recallService()
	registered := registry != nil && service != nil
	if registered {
		toolspalacerecall.Register(registry, service)
	}
	log.Info("palace recall receipt", "module", string(seam.ModulePalaceRecall), "receipt", true,
		"stage", "recall-agent-tool", "tool_family", toolspalacerecall.FamilyName,
		"registered", registered, "service_wired", service != nil, "agent_registry", registry != nil)
	return registered
}
