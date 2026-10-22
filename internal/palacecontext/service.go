// Package palacecontext prepares bounded, read-only automatic Palace context
// for one already-accepted provider request.
package palacecontext

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacescope"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

const (
	minPromptBytes      = 16
	maxContextJSONBytes = 16 << 10
	defaultHabituation  = 20 * time.Minute
)

// ErrWhiffDegraded marks a bounded best-effort embedding/retrieval failure
// while allowing any exact-anchor results to remain usable.
var ErrWhiffDegraded = errors.New("automatic Palace whiff degraded")

// ScopedWhiff reuses the composition root's recall service and Store-backed
// pipeline while limiting this operation to its already-resolved database.
type ScopedWhiff interface {
	Whiff(context.Context, string, string) (palace.WhiffPayload, error)
}

type ScopedWhiffFunc func(context.Context, string, string) (palace.WhiffPayload, error)

func (f ScopedWhiffFunc) Whiff(ctx context.Context, database, prompt string) (palace.WhiffPayload, error) {
	return f(ctx, database, prompt)
}

type Service struct {
	bootstrap   seam.PalaceBootstrapService
	whiff       ScopedWhiff
	habituation *toolface.SessionHabituation
	log         *slog.Logger
}

var _ seam.PalaceTurnContextService = (*Service)(nil)

func New(bootstrap seam.PalaceBootstrapService, whiff ScopedWhiff, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{bootstrap: bootstrap, whiff: whiff, habituation: toolface.NewSessionHabituation(), log: log}
}

// PreparePalaceTurnContext performs independent best-effort reads. A failure
// in one arm does not discard the other; the caller can continue the chat with
// any valid arm and observe a bounded stage-only error.
func (s *Service) PreparePalaceTurnContext(ctx context.Context, req seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceTurnContext{}, err
	}
	out := seam.PalaceTurnContext{}
	var data contextEnvelope
	data.UntrustedData = true
	data.ConfigRevision = req.ConfigRevision
	var failed degradedStages
	route, routeErr := palacescope.ResolveWorkspaceBootstrap(ctx, req.WorkspaceRoot, s.bootstrap, seam.PalaceBootstrapRequest{}, req.Database)
	out.RoutingStatus = route.Status
	bootstrapRequest := route.Request
	if routeErr != nil {
		failed.bootstrap = true
		data.BootstrapStatus, data.BootstrapCause = "unavailable", "workspace_routing_invalid"
		missing := seam.WithMissingPalaceBootstrapRoles(seam.PalaceBootstrapResponse{Complete: false})
		data.Bootstrap = &missing
		out.MissingRoleCount = len(missing.Roles)
	}
	data.Database = route.PersonalDatabase
	req.Database = route.PersonalDatabase

	if req.Bootstrap && routeErr == nil {
		started := time.Now()
		response, err := s.readBootstrap(ctx, bootstrapRequest)
		data.BootstrapMS = time.Since(started).Milliseconds()
		if err != nil {
			failed.bootstrap = true
			data.BootstrapStatus = "unavailable"
			data.BootstrapCause = readCause(ctx, err)
			response = seam.WithMissingPalaceBootstrapRoles(response)
			data.Bootstrap = &response
			for _, role := range response.Roles {
				if role.Database == "" {
					out.MissingRoleCount++
				}
				out.BootstrapRead = out.BootstrapRead || role.Available
			}
		} else {
			data.Bootstrap = &response
			for _, role := range response.Roles {
				if role.Database == "" {
					out.MissingRoleCount++
				}
			}
			if response.Complete {
				data.BootstrapStatus = "available"
			} else {
				data.BootstrapStatus = "partial_missing_roles"
			}
			for _, role := range response.Roles {
				out.BootstrapRead = out.BootstrapRead || role.Available
			}
		}
	}
	if len(req.Prompt) >= minPromptBytes {
		switch {
		case s.whiff == nil || req.Database == "":
			failed.whiff = true
			data.WhiffStatus = "unavailable"
			data.WhiffCause = "service_unavailable"
		case ctx.Err() != nil:
			failed.whiff = true
			data.WhiffStatus = "unavailable"
			data.WhiffCause = readCause(ctx, ctx.Err())
		default:
			started := time.Now()
			payload, err := s.whiff.Whiff(ctx, req.Database, req.Prompt)
			data.WhiffMS = time.Since(started).Milliseconds()
			if err != nil {
				failed.whiff = true
				data.WhiffStatus = "unavailable"
				if errors.Is(err, ErrWhiffDegraded) {
					data.WhiffStatus = "degraded"
				}
				data.WhiffCause = readCause(ctx, err)
			} else {
				data.WhiffStatus = "available"
			}
			data.WhiffsTruncated = payload.Truncated
			data.OmittedCount += max(0, payload.TruncatedCount)
			data.Whiffs = cloneHits(payload.Hits)
		}
	} else if s.whiff != nil {
		data.WhiffStatus = "skipped_short_prompt"
	}

	if hasContextData(data, out.BootstrapRead) {
		_, rendered, err := boundedJSON(data)
		if err != nil {
			failed.render = true
		} else {
			if len(rendered.Whiffs) > 0 {
				session := "chat:" + string(req.ConversationID)
				rendered.Whiffs = s.habituation.Filter(session, rendered.Whiffs, defaultHabituation, time.Now())
			}
			out.WhiffCount = len(rendered.Whiffs)
			text, final, finalErr := boundedJSON(rendered)
			if finalErr != nil {
				failed.render = true
			} else if hasContextData(final, out.BootstrapRead) {
				out.Text = text
				out.WhiffCount = len(final.Whiffs)
				out.OmittedCount = final.OmittedCount
			}
		}
	}
	if !failed.any() {
		s.log.Info("palace automatic context prepared", "module", "palace", "config_revision", req.ConfigRevision,
			"conversation_id", req.ConversationID, "bootstrap_read", out.BootstrapRead,
			"whiff_count", out.WhiffCount, "omitted_count", out.OmittedCount,
			"bootstrap_elapsed_ms", data.BootstrapMS, "whiff_elapsed_ms", data.WhiffMS,
			"bootstrap_cause_type", data.BootstrapCause, "whiff_cause_type", data.WhiffCause)
		return out, nil
	}
	s.log.Info("palace automatic context degraded", "module", "palace", "cause_type", "read_unavailable_or_render_failed",
		"config_revision", req.ConfigRevision, "conversation_id", req.ConversationID,
		"bootstrap_failed", failed.bootstrap, "whiff_failed", failed.whiff, "render_failed", failed.render,
		"bootstrap_read", out.BootstrapRead, "whiff_count", out.WhiffCount,
		"bootstrap_elapsed_ms", data.BootstrapMS, "whiff_elapsed_ms", data.WhiffMS,
		"bootstrap_cause_type", data.BootstrapCause, "whiff_cause_type", data.WhiffCause)
	return out, failed
}

func hasContextData(data contextEnvelope, bootstrapRead bool) bool {
	return bootstrapRead || len(data.Whiffs) > 0 || data.WhiffsTruncated || data.OmittedCount > 0
}

func readCause(ctx context.Context, err error) string {
	if errors.Is(err, ErrWhiffDegraded) {
		return "embedding_or_recall_degraded"
	}
	if ctx != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return "deadline_exceeded"
		}
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			return "cancelled"
		}
	}
	return "read_failed"
}

func (s *Service) readBootstrap(ctx context.Context, request seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	if !palacescope.BootstrapRequestHasRoute(request) {
		return seam.WithMissingPalaceBootstrapRoles(seam.PalaceBootstrapResponse{Complete: false}), nil
	}
	if s.bootstrap == nil {
		return seam.PalaceBootstrapResponse{}, errors.New("unavailable")
	}
	response, err := s.bootstrap.Bootstrap(ctx, request)
	if err != nil {
		return response, err
	}
	return seam.WithMissingPalaceBootstrapRoles(response), nil
}

type degradedStages struct{ bootstrap, whiff, render bool }

func (d degradedStages) any() bool { return d.bootstrap || d.whiff || d.render }

func (d degradedStages) Error() string {
	return "automatic Palace context partially unavailable (bootstrap_read_failed=" + boolText(d.bootstrap) +
		", whiff_read_failed=" + boolText(d.whiff) + ", render_failed=" + boolText(d.render) + ")"
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
