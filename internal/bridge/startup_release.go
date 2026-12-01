package bridge

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DispositionNothingRunningHostStarting is the early reply for controls whose
// live-turn owner has not been composed.
const DispositionNothingRunningHostStarting = "nothing_running_host_starting"

const startupUnavailableMessage = "Gormlin is still starting up, so this was not sent. Try again in a moment."

// cloneDeps is the copy Publish keeps. Deps is a struct of interfaces and funcs
// (copied by assignment); the one slice in it is cloned so the composition can
// go on appending to its master copy without a reader seeing the change.
func cloneDeps(d Deps) Deps {
	d.StateSources = append([]StateSource(nil), d.StateSources...)
	return d
}

// HoldOwner marks an owner as not ready: its requests wait on its own list, even
// after Publish, until ReleaseOwner. An owner that is never held is released by
// Publish. The composition calls it before Publish for an owner that loads later.
func (s *StartupSession) HoldOwner(owner StartupOwner) {
	if owner == "" || owner == OwnerNormal {
		return
	}
	s.mu.Lock()
	if s.held == nil {
		s.held = map[StartupOwner]bool{}
	}
	s.held[owner] = true
	s.mu.Unlock()
	s.log.Info("startup owner held", "module", string(seam.ModuleBridge), "owner", string(owner))
}

// ReleaseOwner marks an owner ready and dispatches everything waiting on it, each
// request on its own goroutine. Before Publish the requests stay listed; Publish
// releases them.
func (s *StartupSession) ReleaseOwner(owner StartupOwner) {
	if owner == "" || owner == OwnerNormal {
		return
	}
	s.mu.Lock()
	delete(s.held, owner)
	reqs := s.takeReadyLocked()
	normal := s.normal
	s.mu.Unlock()
	s.log.Info("startup owner released", "module", string(seam.ModuleBridge), "owner", string(owner), "released", len(reqs))
	s.dispatch(reqs, normal)
}

// takeReadyLocked removes and returns every waiting request whose owner is ready.
// Controls come first. The caller holds s.mu; each returned request has been
// counted in s.workers.
func (s *StartupSession) takeReadyLocked() []startupRequest {
	if !s.normalSet {
		return nil
	}
	var out []startupRequest
	for owner, list := range s.waiting {
		if s.held[owner] {
			continue
		}
		out = append(out, list...)
		delete(s.waiting, owner)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].control != out[j].control {
			return out[i].control
		}
		return out[i].at.Before(out[j].at)
	})
	s.workers.Add(len(out))
	return out
}

// dispatch hands each released request to the router on its own goroutine. The
// router is stateless per call (handleEnvelope takes Deps by value), so there is
// no order or head of line to keep: a slow request delays no other, and a request
// that arrives meanwhile is not queued behind these.
//
// Released requests start in no guaranteed order (the sort in takeReadyLocked
// only fixes the order the goroutines are launched), and a read can start as
// late as its owner's release (queue_wait_ms in the dispatch line). A page that
// gives up on a queued read and re-sends it gets it run twice. That is only safe
// because no query-kind schema mutates (audited 2026-12-01, gormlin_bugs:522
// item 6): schemas registered as both query and command (heartbeat.control,
// conversation workspace/selection/window-state/agent-route/model_choice,
// onboarding.local-models/workspace, palace.similarity.task, storage,
// secure_browsing, routing.pools, worker.roster, computer-use, codex.install,
// subscription.charge.*) accept the query kind only for a read action and refuse
// it for the mutating one. A query that mutates, or costs money per run, must not be added without making a
// queued re-send run once (e.g. dedupe by correlation_id here).
func (s *StartupSession) dispatch(reqs []startupRequest, normal Deps) {
	for _, q := range reqs {
		go func(q startupRequest) {
			defer s.workers.Done()
			s.mu.RLock()
			closing := s.closed || s.closing
			s.mu.RUnlock()
			if closing {
				s.replyFixed(q.env, seam.CodeCancelled, "The application closed before this request started.")
				return
			}
			s.log.Info("startup request dispatched", "module", string(seam.ModuleBridge), "correlation_id", q.env.CorrelationID,
				"schema_version", q.env.SchemaVersion, "owner", string(q.owner), "queue_wait_ms", time.Since(q.at).Milliseconds(),
				"queue_depth", s.Depth())
			s.router.handleEnvelope(q.env, normal)
		}(q)
	}
}

// answerWithoutQueue replies at once to a request that must not wait for Publish.
func (s *StartupSession) answerWithoutQueue(env Envelope, class startupClass) {
	if class.decision == startupUnavailable {
		kind, payload := ErrorReplyCause(env.CorrelationID, seam.CodeRouteUnavailable, startupUnavailableMessage, seam.RefusalStartupIncomplete, env)
		s.router.post(kind, payload, env.CorrelationID)
		s.logAnswered(env, "unavailable", class.reason)
		return
	}
	body, err := nothingRunningBody(env)
	if err != nil {
		s.replyFixed(env, seam.CodeProtocolUnqualified, err.Error())
		s.logAnswered(env, "malformed", class.reason)
		return
	}
	kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
	s.router.post(kind, payload, env.CorrelationID)
	s.logAnswered(env, DispositionNothingRunningHostStarting, class.reason)
}

func (s *StartupSession) logAnswered(env Envelope, disposition, reason string) {
	s.log.Info("startup request answered without queue", "module", string(seam.ModuleBridge), "correlation_id", env.CorrelationID,
		"schema", env.SchemaVersion, "disposition", disposition, "cause", "host_starting", "reason", reason)
}

// nothingRunningBody is the schema's own success reply for "nothing is running".
// The cancel outcomes are a closed wire set, so cancel and conversation stop say
// not_found (the same word a stop of a finished turn gets); the roster and live
// control replies carry the disposition itself.
func nothingRunningBody(env Envelope) (any, error) {
	malformed := seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Malformed control request."}
	switch env.SchemaVersion {
	case SchemaMessageCancel:
		var p seam.MessageCancelRequest
		if json.Unmarshal(env.Payload, &p) != nil {
			return nil, malformed
		}
		return seam.MessageCancelReply{TargetOperationID: p.TargetOperationID, Outcome: seam.CancelNotFound}, nil
	case SchemaConversationStop:
		return seam.ConversationStopReply{Outcome: seam.CancelNotFound}, nil
	case SchemaBrowserControl:
		return BrowserControlResult{Action: BrowserActionStop, Outcome: seam.BrowserOutcomeAccepted}, nil
	case seam.WorkerRosterSchema:
		var p seam.WorkerRosterRequest
		if json.Unmarshal(env.Payload, &p) != nil {
			return nil, malformed
		}
		return seam.WorkerRosterStopOutcome{Disposition: DispositionNothingRunningHostStarting, OperationID: p.OperationID}, nil
	case SchemaLiveControlCommand:
		p, err := decodeLiveControl(env)
		if err != nil {
			return nil, malformed
		}
		now := time.Now().UTC()
		target := seam.LiveControlTarget{OperationID: p.OperationID}
		command := seam.LiveControlCommand{OperationID: p.OperationID, CommandID: p.CommandID, Action: p.Action,
			State: seam.LiveControlAlreadyDone, Target: target, CreatedAt: now, UpdatedAt: now,
			Result: &seam.LiveControlResult{State: seam.LiveControlAlreadyDone, Disposition: DispositionNothingRunningHostStarting,
				NoEffect: true, Target: target, FinishedAt: now}}
		return seam.LiveControlReply{CommandID: p.CommandID, Command: &command}, nil
	}
	return nil, malformed
}

func (s *StartupSession) depthLocked() int {
	n := 0
	for _, list := range s.waiting {
		n += len(list)
	}
	return n
}

// takeAllWaitingLocked empties every owner's list for a close, which answers each
// request itself. The caller holds s.mu.
func (s *StartupSession) takeAllWaitingLocked() []startupRequest {
	var out []startupRequest
	for owner, list := range s.waiting {
		out = append(out, list...)
		delete(s.waiting, owner)
	}
	return out
}
