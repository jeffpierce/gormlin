package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The OpenAI Codex arm of contracts/catalog/source-models.v1.md. The machine
// fact that an executable exists is not a credential, and this arm does not
// treat it as one: it asks the program itself what models it will accept, which
// is the only authority for that list. Nobody types a model id.
//
// The host re-derives the executable exactly as discovery does
// (credential_discovery.go codexRow): the route this host already configured
// first, then the per-OS known-location search. The page's echoed `endpoint` is
// never trusted as a path to launch.
//
// One `codex app-server` child per listing, through the existing transport
// (internal/provider/codex/appserver), with its initialize/initialized
// handshake; one bounded `model/list` paged to exhaustion; then the child is
// closed. No thread is started, no turn is run, and nothing is billed.
//
// ~/.codex/auth.json is never opened by this host and no argument body, reply
// body, or environment value reaches a log line. Only the resolved path, the
// method, the counts, the timing, and a closed cause name do.

// codexListingDeadline bounds one listing child, including spawn and handshake.
// It sits inside seam.SourceModelsDeadline so the whole command still answers.
const codexListingDeadline = 15 * time.Second

// CodexModelListing is what one bounded listing observed. Executable is the
// exact path that was spawned, for the receipt.
type CodexModelListing struct {
	Executable string
	Models     []appserver.Model
	Pages      int
}

// CodexModelLister lists the Codex catalog for this machine. It takes no
// credential and no path: resolving both is the host's job. operationID is the
// command id, so one listing's spawn, method, and outcome share an identity.
type CodexModelLister func(ctx context.Context, operationID string) (CodexModelListing, error)

// codexListingError carries a closed reply cause plus the host-side cause name
// for the debug log. Its text is a cause name, never provider text.
type codexListingError struct {
	cause  seam.SourceModelsCause
	detail string
}

func (e *codexListingError) Error() string { return e.detail }

func codexListingFailure(cause seam.SourceModelsCause, detail string) error {
	return &codexListingError{cause: cause, detail: detail}
}

// listCodex runs the codex-executable arm and records its receipt. Every failure
// is a typed cause: an unlisted inventory is never reported as an empty one.
func (c *SourceModelsCommand) listCodex(ctx context.Context, request seam.SourceModelsRequest) ([]seam.ProviderModel, seam.SourceModelsCause) {
	if c.codex == nil {
		c.log.Debug("source models codex listing", "module", "provider.codex",
			"operation_id", string(request.CommandID), "source_id", request.SourceID,
			"method", appserver.MethodModelList, "state", sourceModelsState(false),
			"cause_type", string(seam.SourceModelsCauseUnsupported), "detail", "codex_lister_unwired")
		return nil, seam.SourceModelsCauseUnsupported
	}
	started := c.now()
	listing, err := c.codex(ctx, string(request.CommandID))
	var (
		cause  seam.SourceModelsCause
		detail string
		rows   []seam.ProviderModel
	)
	if err != nil {
		cause, detail = codexListingCause(ctx, err)
	} else {
		rows = codexModelRows(listing.Models)
	}
	c.log.Debug("source models codex listing", "module", "provider.codex",
		"operation_id", string(request.CommandID), "source_id", request.SourceID,
		"provider", string(request.Provider), "kind", string(request.Kind),
		"executable", listing.Executable, "method", appserver.MethodModelList,
		"pages", listing.Pages, "listed", len(listing.Models), "models", len(rows),
		"state", sourceModelsState(cause == ""), "cause_type", string(cause), "detail", detail,
		"duration_ms", c.now().Sub(started).Milliseconds())
	if cause != "" {
		return nil, cause
	}
	return rows, ""
}

// codexListingCause maps one listing failure onto the closed reply vocabulary
// and names the host-side detail for the debug line.
//
// A protocol this executable does not speak is unsupported: it states what this
// machine's Codex cannot do and asserts nothing about a sign-in. A reply that
// did not match the pinned protocol, or paging that did not terminate, is
// inventory-invalid, because no authoritative inventory was observed. A
// deadline is provider-unavailable and asserts nothing at all.
func codexListingCause(ctx context.Context, err error) (seam.SourceModelsCause, string) {
	if ctx != nil && ctx.Err() != nil {
		return seam.SourceModelsCauseProviderUnavailable, "listing_deadline_exceeded"
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return seam.SourceModelsCauseProviderUnavailable, "listing_deadline_exceeded"
	}
	var host *codexListingError
	if errors.As(err, &host) {
		return host.cause, host.detail
	}
	var listing *appserver.ModelListError
	if errors.As(err, &listing) {
		switch listing.Cause {
		case appserver.ModelListMethodAbsent:
			return seam.SourceModelsCauseUnsupported, string(listing.Cause)
		case appserver.ModelListNotSignedIn:
			return seam.SourceModelsCauseCredentialAbsent, string(listing.Cause)
		case appserver.ModelListProtocolDrift, appserver.ModelListUnbounded:
			return seam.SourceModelsCauseInventoryInvalid, string(listing.Cause)
		default:
			return seam.SourceModelsCauseProviderUnavailable, string(listing.Cause)
		}
	}
	return seam.SourceModelsCauseProviderUnavailable, "listing_failed"
}

// WithCodexAppServer wires the codex-executable listing path to the executable
// this host can re-derive. A nil resources value still wires the arm, because
// the known-location search stands on its own; only an unresolvable executable
// leaves the kind unsupported, and it says so with a cause rather than
// reporting an inventory it never read.
func WithCodexAppServer(resources *Resources) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c == nil {
			return
		}
		lister := &codexAppServerLister{resources: resources, log: c.log,
			options: appserver.ModelListOptions{IncludeHidden: false}}
		c.codex = lister.list
	}
}

// codexAppServerLister resolves the executable for each call and holds nothing
// between calls: the command is stateless.
type codexAppServerLister struct {
	resources *Resources
	log       *slog.Logger
	options   appserver.ModelListOptions
	version   string
}

// list spawns one app-server child, lists, and closes it. The child is closed on
// every path, including a listing failure and a deadline.
func (l *codexAppServerLister) list(ctx context.Context, operationID string) (CodexModelListing, error) {
	executable, ok := l.executable(ctx, operationID)
	if !ok {
		return CodexModelListing{}, codexListingFailure(seam.SourceModelsCauseUnsupported, "codex_executable_unavailable")
	}
	listing := CodexModelListing{Executable: executable}
	env, names, err := codexListingEnvironment()
	if err != nil {
		return listing, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, codexListingDeadline)
	defer cancel()
	version := l.version
	if version == "" {
		version = "gormlin-source-models"
	}
	l.log.Debug("codex model listing spawn", "module", "provider.codex", "operation_id", operationID,
		"executable", executable, "method", appserver.MethodModelList, "env_names", names)
	conn, err := appserver.Dial(dialCtx, appserver.Options{Binary: executable, Env: env,
		ClientName: "gormlin", ClientVersion: version,
		Capabilities: &appserver.Capabilities{ExperimentalAPI: true}})
	if err != nil {
		if dialCtx.Err() != nil && ctx.Err() == nil {
			return listing, codexListingFailure(seam.SourceModelsCauseProviderUnavailable, "codex_handshake_deadline_exceeded")
		}
		return listing, codexListingFailure(seam.SourceModelsCauseProviderUnavailable, "codex_handshake_failed")
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			l.log.Debug("codex model listing child close incomplete", "module", "provider.codex",
				"operation_id", operationID, "executable", executable, "cause_type", "child_close_incomplete")
		}
	}()
	result, err := appserver.ListModels(dialCtx, conn, l.options)
	listing.Models, listing.Pages = result.Models, result.Pages
	if err != nil {
		if dialCtx.Err() != nil && ctx.Err() == nil {
			return listing, codexListingFailure(seam.SourceModelsCauseProviderUnavailable, "listing_deadline_exceeded")
		}
		return listing, err
	}
	return listing, nil
}

// executable re-derives the path discovery would report from the current route
// installation, then the known-location search when no route is configured.
// The page's echoed endpoint is never used, so no page can name a program.
func (l *codexAppServerLister) executable(ctx context.Context, operationID string) (string, bool) {
	var authority *config.Authority
	if l.resources != nil && l.resources.native != nil {
		authority = l.resources.native.config
	}
	selection, routeID, selected, err := selectedCodexInstallation(ctx, authority, l.resources)
	if err != nil {
		l.log.Debug("source models Codex installation selection unavailable", "module", "provider.codex",
			"operation_id", operationID, "cause_type", "configuration_unavailable")
		return "", false
	}
	if selected {
		l.log.Debug("source models Codex installation selected", "module", "provider.codex",
			"operation_id", operationID, "route_id", routeID,
			"installation_kind", selection.Kind, "installation_path", selection.Path)
		resolved := resolveCodexInstallation(selection, l.log, operationID)
		return resolved.Path, resolved.Path != ""
	}
	search := locateCodexExecutable(l.log, operationID)
	if search.Path == "" {
		return "", false
	}
	selection = search.Installation
	if selection.Kind == "" {
		selection = providerconfig.CodexInstallationForPath(search.Path)
	}
	resolved := resolveCodexInstallation(selection, l.log, operationID)
	return resolved.Path, resolved.Path != ""
}
