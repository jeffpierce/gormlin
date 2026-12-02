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
	degraded    degradedOutage // one WARN per outage of degraded turns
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
	route, prepared, routeErr := s.prepareRoute(ctx, req)
	out.RoutingStatus = route.Status
	bootstrapRequest := route.Request
	if routeErr != nil {
		failed.bootstrap = true
		data.BootstrapStatus, data.BootstrapCause = "unavailable", workspaceRouteCause(route.Status, routeErr)
		missing := seam.WithMissingPalaceBootstrapRoles(seam.PalaceBootstrapResponse{Complete: false})
		data.Bootstrap = &missing
		out.MissingRoleCount = len(missing.Roles)
	}
	data.Database = route.PersonalDatabase
	personalFailed := req.PersonalDatabaseFailure != "" && req.Database != ""
	if personalFailed {
		failed.personal = true
		data.PersonalStatus, data.PersonalCause = "unavailable", personalFailureCause(req.PersonalDatabaseFailure)
	}
	req.Database = route.PersonalDatabase

	if req.Bootstrap && routeErr == nil {
		started := time.Now()
		var response seam.PalaceBootstrapResponse
		var err error
		if prepared != nil {
			if palacescope.BootstrapRequestHasRoute(seam.PalaceBootstrapRequest{Scope: &route.ResolvedScope}) {
				// Every unrouted role is reported missing and the answer incomplete,
				// as readBootstrap reports it for an unprepared read.
				if response, err = prepared(ctx); err == nil {
					response = seam.WithMissingPalaceBootstrapRoles(response)
				}
			} else {
				response = seam.WithMissingPalaceBootstrapRoles(seam.PalaceBootstrapResponse{Complete: false})
			}
		} else {
			response, err = s.readBootstrap(ctx, bootstrapRequest)
		}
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
		case req.Database == "":
			// No personal scope was resolved, so no whiff was attempted. An
			// invalid workspace route is already recorded as a bootstrap failure.
			data.WhiffStatus = "skipped_no_scope"
		case s.whiff == nil:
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

	if err := ctx.Err(); err != nil {
		return seam.PalaceTurnContext{}, err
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
		s.degraded.recover(s.log, "module", "palace", "config_revision", req.ConfigRevision, "conversation_id", req.ConversationID)
		return out, nil
	}
	whiffOwned := failed.whiff && !failed.bootstrap && !failed.personal && !failed.render && data.WhiffStatus == "degraded"
	s.degraded.fail(s.log, degradedCause(failed, data), whiffOwned, "module", "palace", "cause_type", "read_unavailable_or_render_failed",
		"config_revision", req.ConfigRevision, "conversation_id", req.ConversationID,
		"bootstrap_failed", failed.bootstrap, "whiff_failed", failed.whiff, "personal_failed", failed.personal, "render_failed", failed.render,
		"bootstrap_read", out.BootstrapRead, "whiff_count", out.WhiffCount,
		"bootstrap_elapsed_ms", data.BootstrapMS, "whiff_elapsed_ms", data.WhiffMS,
		"bootstrap_cause_type", data.BootstrapCause, "whiff_cause_type", data.WhiffCause,
		"personal_cause_type", data.PersonalCause, "routing_status", out.RoutingStatus)
	return out, failed
}

func hasContextData(data contextEnvelope, bootstrapRead bool) bool {
	return bootstrapRead || len(data.Whiffs) > 0 || data.WhiffsTruncated || data.OmittedCount > 0 || data.PersonalStatus == "unavailable" || data.BootstrapStatus == "unavailable" ||
		data.WhiffStatus == "degraded" || data.WhiffStatus == "unavailable"
}

func readCause(ctx context.Context, err error) string {
	var whiff whiffFailure
	if errors.As(err, &whiff) {
		return string(whiff)
	}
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

type degradedStages struct{ bootstrap, whiff, personal, render bool }

func (d degradedStages) any() bool { return d.bootstrap || d.whiff || d.personal || d.render }

// WhiffIncomplete lets the message owner surface a nonfatal retrieval failure
// without mistaking a valid empty recall or a different failed stage for one.
func (d degradedStages) WhiffIncomplete() bool { return d.whiff }

func (d degradedStages) ContextIncomplete() bool { return d.any() }

func (d degradedStages) Error() string {
	return "automatic Palace context partially unavailable (bootstrap_read_failed=" + boolText(d.bootstrap) +
		", whiff_read_failed=" + boolText(d.whiff) + ", personal_failed=" + boolText(d.personal) + ", render_failed=" + boolText(d.render) + ")"
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
