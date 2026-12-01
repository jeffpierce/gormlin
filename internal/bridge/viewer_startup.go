package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewStartupViewerSession constructs a saved-chat viewer. The host supplies its
// registered endpoint and saved-chat owners and keeps them alive through Retire.
// Start sends ChatOnly Ready. Saved chat, retained goal and DAG controls,
// command-job Cancel and provider Recovery Stop run before full publication.
// Other known reads and page events wait in a bounded queue for full Ready.
// Expired waits get route-unavailable/startup-incomplete. A refused command
// must be submitted again explicitly.
func NewStartupViewerSession(ch seam.PageChannel, early Deps, ready hostwire.HostReady) (*ViewerSession, error) {
	if early.Conversations == nil || early.Journal == nil || early.Lanes == nil {
		return nil, errors.New("bridge: startup viewer requires conversation, journal and lane owners")
	}
	if err := qualifyViewerReady(early.Endpoint, ready, true); err != nil {
		return nil, err
	}
	early.ChatOnly = true
	return newViewerSession(ch, early, ready, nil)
}

// Publish promotes a started startup viewer once. Both arguments must describe
// the same viewer endpoint and host incarnation as the early Ready. Full Ready
// is queued before the full publisher may post. Ingress observes full owners
// as soon as it can answer that Ready, on the existing page handler.
func (s *ViewerSession) Publish(normal Deps, ready hostwire.HostReady, fanout *StateFanout) error {
	s.mu.Lock()
	switch s.ingress.Load().phase {
	case viewerClosed:
		return s.refusePublishLocked(ErrViewerRetired)
	case viewerPending:
		return s.refusePublishLocked(errors.New("bridge: viewer must start before publication"))
	case viewerFull:
		return s.refusePublishLocked(errors.New("bridge: viewer already published"))
	}
	if err := validateNormalDeps(normal); err != nil {
		return s.refusePublishLocked(err)
	}
	if err := qualifyViewerReady(normal.Endpoint, ready, false); err != nil {
		return s.refusePublishLocked(err)
	}
	if *normal.Endpoint != *s.deps.Endpoint || ready.HostIncarnation != s.ready.HostIncarnation {
		return s.refusePublishLocked(errors.New("bridge: viewer publication identity changed"))
	}
	if fanout == nil {
		return s.refusePublishLocked(errors.New("bridge: host state fanout is required"))
	}
	normal = cloneDeps(normal)
	normal.Endpoint, normal.Log = s.deps.Endpoint, s.log
	normal.ChatOnly, normal.ChatFirstPaint = false, nil
	ready.Endpoint = normal.Endpoint
	if err := s.publishLocked(normal, ready, fanout); err != nil {
		// A failed subscription leaves early chat open. A failed enqueue
		// makes wire delivery unusable and retires the subscribed viewer.
		if s.sub == nil {
			return s.refusePublishLocked(err)
		}
		s.fenceLocked(err)
		s.mu.Unlock()
		return s.failPublication("publish", err)
	}
	waiting := append([]viewerRequest(nil), s.waiting...)
	s.waiting = nil
	for i := range waiting {
		if waiting[i].timer != nil {
			waiting[i].timer.Stop()
		}
	}
	s.mu.Unlock()
	s.phaseReceipt("viewer.published", viewerFull)
	for _, request := range waiting {
		s.log.Info("viewer startup request released", "module", "bridge", "receipt", true, "schema_version", request.env.SchemaVersion,
			"correlation_id", request.env.CorrelationID, "cause", "owner_ready", "queue_wait_ms", time.Since(request.at).Milliseconds())
		go s.router.handle(request.kind, request.raw, normal)
	}
	return nil
}

func (s *ViewerSession) refusePublishLocked(err error) error {
	phase := s.ingress.Load().phase
	s.mu.Unlock()
	s.phaseReceipt("viewer.publish_refused", phase, "cause", err)
	return err
}

func (s *ViewerSession) publishLocked(deps Deps, ready hostwire.HostReady, fanout *StateFanout) error {
	publisher := s.router.StateChanges().(*statePublisher)
	publisher.deliveryReady = s.deliver // installed before sharing via Subscribe
	sub, err := fanout.Subscribe(s.router, StateSubscriptionOptions{})
	if err != nil {
		return fmt.Errorf("bridge: viewer state subscription: %w", err)
	}
	s.sub = sub
	// Publish one routing snapshot before announcing it. Ingress never waits
	// on Publish, so a request uses the owners it found when it arrived.
	s.router.setLanes(deps.Lanes)
	s.ingress.Store(&viewerIngress{phase: viewerFull, deps: deps})
	if err := s.postReadyLocked(ready); err != nil {
		return err
	}
	s.router.viewerFrames.enable(publisher)
	close(s.deliver)
	go s.watch(sub)
	return nil
}

func qualifyViewerReady(endpoint *seam.SurfaceEndpoint, ready hostwire.HostReady, chatOnly bool) error {
	if endpoint == nil || endpoint.EndpointID == "" || endpoint.PrincipalID == "" || endpoint.HostID == "" ||
		ready.Endpoint == nil || *ready.Endpoint != *endpoint {
		return errors.New("bridge: viewer Ready requires its qualified endpoint")
	}
	if ready.Schema != hostwire.SchemaHostReady || ready.HostIncarnation == "" || ready.ChatOnly != chatOnly {
		return errors.New("bridge: viewer Ready requires the host incarnation and matching phase")
	}
	if ready.Attachment != nil && ready.Attachment.EndpointID != endpoint.EndpointID {
		return errors.New("bridge: viewer Ready attachment belongs to another endpoint")
	}
	return nil
}

func (s *ViewerSession) handleEarly(kind string, raw json.RawMessage, deps Deps) {
	arrived := time.Now()
	epoch := deps.Lanes.requestEpoch()
	env, err := Decode(kind, raw)
	if err != nil || !KnownSchema(env.Kind, env.SchemaVersion) {
		s.router.handle(kind, raw, deps)
		return
	}
	if env.Kind == KindCommand && env.SchemaVersion == SchemaRecoveryStop {
		s.router.routeStartupRecoveryStop(deps.Lanes.captureRequestFrom(env, epoch), deps.StartupRecoveryStop, deps.Lanes, "viewer_early", arrived)
		return
	}
	if startupDAGRequest(env) {
		s.router.routeStartupDAG(deps.Lanes.captureRequestFrom(env, epoch), deps, "viewer_early", arrived)
		return
	}
	if startupJobCancelRequest(env) {
		s.router.routeStartupJobCancel(deps.Lanes.captureRequestFrom(env, epoch), deps, "viewer_early", arrived)
		return
	}
	if !startupChatRequest(env) && (env.Kind == KindQuery || env.SchemaVersion == seam.SchemaUIEvent) {
		s.mu.Lock()
		route := s.ingress.Load()
		if route.phase == viewerFull {
			s.mu.Unlock()
			s.router.handleEnvelope(deps.Lanes.captureRequestFrom(env, epoch), route.deps)
			return
		}
		if route.phase != viewerEarly {
			s.mu.Unlock()
			cause := "viewer_not_early"
			if route.phase == viewerClosed {
				cause = "viewer_retired"
			}
			s.log.Info("viewer startup request dropped", "module", "bridge", "receipt", true,
				"correlation_id", env.CorrelationID, "schema_version", env.SchemaVersion,
				"cause", cause, "queue_wait_ms", time.Since(arrived).Milliseconds())
			return
		}
		s.waitSeq++
		request := viewerRequest{id: s.waitSeq, kind: kind, raw: append(json.RawMessage(nil), raw...), env: env, at: arrived}
		request.timer = time.AfterFunc(s.waitBound, func() { s.expireStartupRequest(request.id, env) })
		s.waiting = append(s.waiting, request)
		depth := len(s.waiting)
		s.mu.Unlock()
		s.log.Info("viewer startup request queued", "module", "bridge", "receipt", true, "correlation_id", env.CorrelationID,
			"schema_version", env.SchemaVersion, "kind", env.Kind, "queue_depth", depth, "cause", "owner_not_ready")
		return
	}
	if !startupChatRequest(env) {
		s.phaseReceipt("viewer.ingress_refused", viewerEarly, "cause", seam.RefusalStartupIncomplete,
			"correlation_id", env.CorrelationID, "schema_version", env.SchemaVersion, "kind", env.Kind)
		s.router.replyErrorCause(env, seam.CodeRouteUnavailable, startupUnavailableMessage, seam.RefusalStartupIncomplete, s.log)
		return
	}
	s.router.handleEnvelope(deps.Lanes.captureRequestFrom(env, epoch), deps)
}

func (s *ViewerSession) expireStartupRequest(id uint64, env Envelope) {
	s.mu.Lock()
	removed := false
	for i := range s.waiting {
		if s.waiting[i].id == id {
			s.waiting = append(s.waiting[:i], s.waiting[i+1:]...)
			removed = true
			break
		}
	}
	depth := len(s.waiting)
	s.mu.Unlock()
	if !removed {
		return
	}
	s.log.Warn("viewer startup request wait expired", "module", "bridge", "receipt", true,
		"correlation_id", env.CorrelationID, "schema_version", env.SchemaVersion,
		"cause", "owner_not_ready", "queue_depth", depth)
	s.router.replyErrorCause(env, seam.CodeRouteUnavailable, startupUnavailableMessage, seam.RefusalStartupIncomplete, s.log)
}
