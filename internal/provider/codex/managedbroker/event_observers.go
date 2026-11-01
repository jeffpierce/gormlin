package managedbroker

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

type mcpStartupStatus struct {
	Name          string  `json:"name"`
	Status        string  `json:"status"`
	FailureReason *string `json:"failureReason"`
	Error         *string `json:"error"`
}

// mcpStartupDetails returns only fixed-schema, body-safe status fields for
// Gormlin's scoped endpoint. Provider error text can contain its config URL.
func mcpStartupDetails(params []byte) []any {
	var status mcpStartupStatus
	if json.Unmarshal(params, &status) != nil || status.Name != "gormlin_host" {
		return nil
	}
	state := status.Status
	switch state {
	case "starting", "ready", "failed", "cancelled":
	default:
		// Outside the known set: carry the reported value, bounded.
		state = rawStartupState(state)
	}
	reason := "none"
	if status.FailureReason != nil {
		switch *status.FailureReason {
		case "reauthenticationRequired":
			reason = "reauthentication_required"
		default:
			reason = "other"
		}
	}
	errorClass := "none"
	if status.Error != nil && *status.Error != "" {
		errorClass = classifyMCPStartupError(*status.Error)
	}
	return []any{"server", "gormlin_host", "status", state,
		"failure_reason", reason, "error_class", errorClass}
}

func classifyMCPStartupError(value string) string {
	value = strings.ToLower(value)
	switch {
	case strings.Contains(value, "timeout"):
		return "timeout"
	case strings.Contains(value, "refused") || strings.Contains(value, "unreachable"):
		return "connection_unavailable"
	case strings.Contains(value, "initialize") || strings.Contains(value, "protocol"):
		return "initialization_or_protocol"
	default:
		return "provider_reported"
	}
}

func processObservation(method string) bool {
	switch method {
	case appserver.NotifAccountUpdated, appserver.NotifAccountRateLimits, "account/login/completed", "mcpServer/startupStatus/updated", "mcpServer/oauthLogin/completed", "warning", "sessionConfigured", "model/availability/changed":
		return true
	case "remoteControl/status/changed", "deprecationNotice":
		return true
	case "configWarning", "windows/worldWritableWarning", "windowsSandbox/setupCompleted", "app/list/updated", "skills/changed":
		// Thread-less process notices. Routing them as turn events would fail
		// every participant with semantic_event_owner_missing.
		return true
	}
	return false
}

func terminalStatus(s string) bool { return s == "completed" || s == "interrupted" || s == "failed" }

func observerEvent(method string) bool {
	return method == appserver.NotifTurnCompleted || method == appserver.NotifThreadStatus || method == appserver.NotifTurnStarted || method == appserver.NotifThreadClosed
}

func (b *broker) copyObserversLocked(event managedprocess.Event, ids eventIdentity) bool {
	if event.Request || !observerEvent(event.Method) {
		return false
	}
	delivered := false
	for p := range b.participants {
		if p.spec.Kind == "dispatch" || p.spec.Kind == "context-compaction" || p.released || p.thread != ids.ThreadID || (ids.TurnID != "" && p.turn != ids.TurnID) {
			continue
		}
		if event.Method == appserver.NotifTurnCompleted && terminalStatus(ids.Turn.Status) && !p.terminalSeen {
			p.terminalStatus = ids.Turn.Status
			p.terminalSeen = true
			close(p.terminal)
		}
		copyEvent, ok := event.Clone()
		if !ok {
			b.failLocked(failure("event_lease_released"))
			return delivered
		}
		b.deliverLocked(p, copyEvent)
		delivered = true
	}
	return delivered
}

// deliverThreadWarningLocked hands a "warning" that names an owned thread to
// that thread's dispatch participant as well, so the chat can show it. It is
// advisory: a full participant queue drops the copy (recorded) and never
// fails the participant.
func (b *broker) deliverThreadWarningLocked(event managedprocess.Event, ids eventIdentity) {
	if event.Method != "warning" || event.Request || !identifier(ids.ThreadID) {
		return
	}
	owner := b.threads[ids.ThreadID]
	if owner == nil || owner.spec.Kind != "dispatch" || owner.released || owner.failure != nil || owner.closing {
		return
	}
	copyEvent, ok := event.Clone()
	if !ok {
		return
	}
	select {
	case owner.events <- copyEvent:
		b.record(owner, "thread_warning_delivered", "none")
	default:
		copyEvent.Release()
		b.record(owner, "thread_warning_dropped", "participant_queue_full")
	}
}

// rawStartupState carries a provider-reported value verbatim when it is token-shaped
// (at most 64 bytes of identifier characters); an absent value reads
// "unreported" and a free-text one "non_token_value", so no message body is logged.
func rawStartupState(v string) string {
	if v == "" {
		return "unreported"
	}
	if len(v) > 64 {
		return "non_token_value"
	}
	for _, r := range v {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("_-.[]", r) {
			return "non_token_value"
		}
	}
	return v
}
