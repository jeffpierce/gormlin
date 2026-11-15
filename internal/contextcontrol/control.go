// Package contextcontrol coordinates controlled closeout through the existing
// Palace and conversation owners. It does not dispatch a model or own an inbox.
package contextcontrol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type Bootstrap interface {
	seam.PalaceBootstrapService
	ResolveBootstrapScope(context.Context, seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error)
}

type Authority struct {
	Store     seam.ContextRolloverStore
	Palace    seam.PalaceMemoryService
	Bootstrap Bootstrap
	Logger    *slog.Logger
	active    sync.Map
	causes    sync.Map
	listMu    sync.Mutex
	listCause string
}

func (a *Authority) log() *slog.Logger {
	if a.Logger != nil {
		return a.Logger
	}
	return slog.Default()
}

// Request pins resolved role routing with the agent-authored closeout before
// the calling operation ends. No successor exists at this stage.
func (a *Authority) Request(ctx context.Context, start seam.ContextRolloverStart) (seam.ContextRollover, error) {
	if a.Store == nil || a.Palace == nil || a.Bootstrap == nil {
		return seam.ContextRollover{}, errors.New("controlled compaction requires the conversation and Palace owners")
	}
	scope, err := a.Bootstrap.ResolveBootstrapScope(ctx, seam.PalaceBootstrapRequest{Profile: start.Profile, Scope: start.Scope})
	if err != nil {
		return seam.ContextRollover{}, fmt.Errorf("resolve controlled-compaction Palace roles: %w", err)
	}
	if scope.Sessions == "" || scope.Handoff == "" {
		return seam.ContextRollover{}, errors.New("the selected Palace scope needs sessions and handoff databases for controlled compaction")
	}
	// Resolution turns either a named profile or an explicit scope into the
	// concrete role routing that the rollover store pins. Persist one routing
	// form only: BeginContextRollover rejects requests that carry both.
	start.Profile = ""
	start.Scope = &scope
	result, err := a.Store.BeginContextRollover(ctx, start)
	if err == nil {
		a.log().Info("context: controlled closeout requested", "module", "message", "command_id", result.CommandID,
			"conversation_id", result.Predecessor.ConversationID, "source_operation_id", result.SourceOperationID, "phase", result.Phase)
	}
	return result, err
}

// FinishPending is called after terminal retention and once at startup.
// Durable owner progress, not a second message dispatcher, handles restart.
func (a *Authority) FinishPending(ctx context.Context, sourceOperation seam.OpaqueID) ([]seam.ContextRollover, error) {
	if a.Store == nil {
		return nil, nil
	}
	var preparationErr error
	if preparer, ok := a.Store.(interface {
		PreparePendingContextRollovers(context.Context) error
	}); ok {
		preparationErr = preparer.PreparePendingContextRollovers(ctx)
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(preparationErr, err)
	}
	pending, err := a.Store.ListPendingContextRollovers(ctx)
	a.observeListing(err)
	if err != nil {
		return nil, errors.Join(preparationErr, err)
	}
	var completed []seam.ContextRollover
	failures := []error{preparationErr}
	for _, item := range pending {
		if sourceOperation != "" && item.SourceOperationID != sourceOperation {
			continue
		}
		if _, busy := a.active.LoadOrStore(item.CommandID, true); busy {
			continue
		}
		result, err := a.finish(ctx, item)
		a.active.Delete(item.CommandID)
		if err != nil {
			if recorder, ok := a.Store.(interface {
				RecordContextRolloverCause(context.Context, seam.OpaqueID, string) error
			}); ok {
				if recordErr := recorder.RecordContextRolloverCause(ctx, item.CommandID, err.Error()); recordErr != nil {
					err = errors.Join(err, recordErr)
				}
			}
			last, _ := a.causes.Swap(item.CommandID, err.Error())
			if last != err.Error() {
				a.log().Warn("context: controlled closeout incomplete", "module", "message", "command_id", item.CommandID,
					"conversation_id", item.Predecessor.ConversationID, "phase", item.Phase, "cause", err, "effect", "rollover not finished; retried on the next pass")
			}
			failures = append(failures, err)
			continue
		}
		completed = append(completed, result)
		a.causes.Delete(item.CommandID)
	}
	return completed, errors.Join(failures...)
}

// observeListing logs a failed read of the pending closeouts once per cause,
// and its recovery. The periodic recovery pass keeps no other record of it.
// A cancelled read is shutdown, not a fault.
func (a *Authority) observeListing(err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	cause := ""
	if err != nil {
		cause = err.Error()
	}
	a.listMu.Lock()
	previous := a.listCause
	a.listCause = cause
	a.listMu.Unlock()
	switch {
	case cause == previous:
	case cause == "":
		a.log().Info("context: pending closeouts readable again", "module", "message", "previous_cause", previous)
	default:
		a.log().Warn("context: pending closeouts unreadable", "module", "message", "cause", cause,
			"effect", "pending controlled closeouts are not finished; retried on the next pass")
	}
}

func (a *Authority) finish(ctx context.Context, item seam.ContextRollover) (seam.ContextRollover, error) {
	if item.Phase != "handoff_ready" && item.Phase != "committed" {
		commit, err := a.retainPalaceHandoff(ctx, item)
		if err != nil {
			return item, err
		}
		item, err = a.Store.RetainContextRolloverHandoff(ctx, commit)
		if err != nil {
			return item, err
		}
	}
	result, err := a.Store.CommitContextRollover(ctx, item.CommandID)
	if err == nil {
		a.log().Info("context: controlled closeout completed", "module", "message", "command_id", result.CommandID,
			"predecessor", result.Predecessor.ConversationID, "successor", result.Successor,
			"session_ref", result.SessionMemoryRef, "handoff_ref", result.HandoffMemoryRef)
	}
	return result, err
}
