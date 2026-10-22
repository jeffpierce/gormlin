package managedhome

import "github.com/jeffpierce/gormlin/internal/seam"

func (m *Manager) logV2Observed(event string, h *Home, marker leaseMarker, jobState, cause string, owner, child seam.HostProcessObservation) {
	if m == nil || m.log == nil || h == nil {
		return
	}
	m.log.Info("managed native lease v2 observation", "receipt", true, "event", event, "owner_contract", marker.OwnerContract, "pgid", leasePGID(marker), "home_id", h.affinity.HomeID, "lease_nonce", marker.Nonce, "owner_pid", marker.Host.PID, "owner_creation", marker.Host.CreationToken, "session_id", marker.SessionID, "child_pid", marker.PID, "child_creation", marker.CreationToken, "owner_state", owner.State, "owner_reason", owner.Reason, "child_state", child.State, "child_reason", child.Reason, "job_state", jobState, "cause", cause)
}

func (m *Manager) logV2(event string, h *Home, marker leaseMarker, jobState, cause string) {
	if m == nil || m.log == nil || h == nil {
		return
	}
	m.log.Info("managed native lease v2 receipt", "receipt", true, "event", event, "owner_contract", marker.OwnerContract, "pgid", leasePGID(marker), "home_id", h.affinity.HomeID, "lease_nonce", marker.Nonce, "owner_pid", marker.Host.PID, "owner_creation", marker.Host.CreationToken, "session_id", marker.SessionID, "child_pid", marker.PID, "child_creation", marker.CreationToken, "job_state", jobState, "cause", cause)
}
