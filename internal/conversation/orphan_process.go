package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetHostProcessObserver is configured once before sharing the store.
func (s *Store) SetHostProcessObserver(observer seam.HostProcessObserver) {
	s.hostProcessObserver = observer
}

// SetAgentActivityReader supplies the current host message authority. Durable
// dispatch rows remain useful provenance, but this reader is the liveness gate.
func (s *Store) SetAgentActivityReader(reader seam.AgentActivityReader) {
	s.activityReader = reader
}

// SetDispatchActivityReader provides exact in-memory liveness for chat
// operations. Missing/error observations are never treated as an idle proof.
func (s *Store) SetDispatchActivityReader(reader seam.DispatchActivityReader) {
	s.dispatchActivityReader = reader
}

// SetCommandJobActivityReader supplies current command-job ownership. The
// durable job repository remains the lifecycle/result authority.
func (s *Store) SetCommandJobActivityReader(reader seam.CommandJobActivityReader) {
	s.commandJobActivity = reader
}

// SetCurrentEndpoint qualifies retained work to this host endpoint incarnation.
func (s *Store) SetCurrentEndpoint(endpoint seam.SurfaceEndpoint) {
	s.currentEndpoint = &endpoint
}

func validProcessIdentity(id seam.HostProcessIdentity) bool {
	return id.MachineID != "" && id.PID != 0 && id.CreationToken != ""
}

// RegisterEndpointProcess binds OS-captured identity before accepting any work.
// It cannot retroactively assign process evidence to work the endpoint already
// accepted. The identity lives as long as this process.
func (s *Store) RegisterEndpointProcess(ctx context.Context, e seam.SurfaceEndpoint, id seam.HostProcessIdentity) error {
	if !validProcessIdentity(id) {
		return orphanHeld("process_identity_missing", "A complete host-owned process identity is required.")
	}
	orphanMem.mu.Lock()
	orphanMem.processes[e.EndpointID] = endpointProcessRecord{Identity: id}
	orphanMem.mu.Unlock()
	s.log.Info("conversation.endpoint.process_registered", "module", "conversation", "endpoint_id", e.EndpointID, "host_id", e.HostID, "process_id", id.PID)
	return nil
}

func endpointProcess(_ context.Context, e seam.SurfaceEndpoint) (seam.HostProcessIdentity, bool, error) {
	rec, ok := orphanProcess(e.EndpointID)
	if !ok {
		return seam.HostProcessIdentity{}, false, nil
	}
	return rec.Identity, true, nil
}

func (s *Store) observeOwner(ctx context.Context, c orphanCandidate) (out seam.HostProcessObservation) {
	out = seam.HostProcessObservation{State: "unavailable", Reason: "owner_identity_missing", ObservedAt: time.Now().UTC()}
	if !c.identityKnown {
		return out
	}
	if s.hostProcessObserver == nil {
		out.Reason = "observer_unavailable"
		return out
	}
	defer func() {
		if recover() != nil {
			out = seam.HostProcessObservation{State: "failed", Reason: "observer_failed", ObservedAt: time.Now().UTC()}
		}
	}()
	out = s.hostProcessObserver(ctx, c.identity)
	if out.ObservedAt.IsZero() || !hostProcessStateValid(out.State) {
		out = seam.HostProcessObservation{State: "failed", Reason: "observation_invalid", ObservedAt: time.Now().UTC()}
	}
	return out
}

func hostProcessStateValid(state string) bool {
	switch state {
	case "alive", "dead", "unavailable", "failed", "unsupported", "interrupted":
		return true
	}
	return false
}

func orphanHeld(cause, message string) error {
	return journalError(seam.CodeOrphanHeld, cause, message)
}
