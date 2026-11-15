package alerts

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// ToastActivationScheme is the protocol this host registers under HKCU and
	// the scheme a delivered notification activates. It replaces the earlier
	// placeholder `gormlin-alert:` prefix, which no receiver could ever accept
	// because nothing registered it.
	ToastActivationScheme = "gormlin"
	// ToastActivationAuthority routes an activation to the Alerts surface. A
	// future operational route uses its own authority word rather than
	// overloading this one.
	ToastActivationAuthority = "alert"
	// ToastActivationPath is the open-an-exact-event verb.
	ToastActivationPath = "/open"
)

// ActivationPrefix is the exact URI prefix an alert activation carries.
const ActivationPrefix = ToastActivationScheme + "://" + ToastActivationAuthority + ToastActivationPath + "?"

// Activation is one parsed OS activation identity.
//
// HoldGenerationSet distinguishes "the notification named generation 0" from
// "the notification named no generation at all", because substituting a
// generation is forbidden.
type Activation struct {
	ProfileRoot       string
	EventID           string
	EventKind         seam.AlertEventKind
	HoldID            string
	HoldGeneration    int64
	HoldGenerationSet bool
	RunID             string
	TaskID            string
	AttemptID         string
	PolicyParkID      string
	OperationID       string
	ConversationID    string
	// URIBytes is the received length, for receipts. The URI itself is not
	// retained beyond parsing.
	URIBytes int
}

// ToastLaunchArgument is the activation identity carried by a delivered toast:
// a `gormlin://alert/open?` URI whose query is the exact event identity.
//
// Opening an event must select the exact hold
// generation, and a settled or replaced hold never be silently
// substituted. So the query names the event, its kind, and - for an operator
// hold - the hold id together with the generation the creation event carried.
// Run, task and attempt coordinates are included when the event has them.
//
// It carries no credential, no token, no transcript or page body, and no
// free-form provider message: only durable event coordinates.
func ToastLaunchArgument(event seam.AlertEvent, profileRoot ...string) string {
	identity := url.Values{}
	if len(profileRoot) > 0 && profileRoot[0] != "" {
		identity.Set("profile_root", profileRoot[0])
	}
	identity.Set("event_id", event.ID)
	identity.Set("event_kind", string(event.EventKind))
	if event.HoldID != "" {
		identity.Set("hold_id", event.HoldID)
		identity.Set("hold_generation", strconv.FormatInt(event.HoldGeneration, 10))
	}
	if event.PolicyParkID != "" {
		identity.Set("policy_park_id", event.PolicyParkID)
		identity.Set("operation_id", event.OperationID)
		identity.Set("conversation_id", event.ConversationID)
	}
	// full is a distinct map: the fallback below must be able to fall back to
	// identity alone, which it cannot do if the two alias one another.
	full := url.Values{}
	for name, values := range identity {
		full[name] = values
	}
	for name, value := range map[string]string{"run_id": event.RunID, "task_id": event.TaskID, "attempt_id": event.AttemptID} {
		if value != "" {
			full.Set(name, value)
		}
	}
	argument := ActivationPrefix + full.Encode()
	if len(argument) <= maxToastLaunchBytes {
		return argument
	}
	// Identity outranks convenience: keep the fields that select the exact
	// event and drop the navigational coordinates rather than truncating an id.
	return ActivationPrefix + identity.Encode()
}

// IsActivationURI reports whether raw is addressed to this host's protocol. It
// is deliberately cheap and total, so argv scanning never has to guess.
func IsActivationURI(raw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), ToastActivationScheme+":")
}

// ParseActivation decodes one activation URI.
//
// The URI arrives from the operating system through a command line, so it is
// untrusted input: an unknown scheme, an unknown authority, a missing event id
// or an unparseable generation is a typed refusal, never a best guess at which
// event was meant. Selecting the wrong event is worse than reporting that the
// activation could not be resolved.
func ParseActivation(raw string) (Activation, error) {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return Activation{}, fmt.Errorf("alerts: activation URI does not parse: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, ToastActivationScheme) {
		return Activation{}, fmt.Errorf("alerts: activation scheme %q is not %q", parsed.Scheme, ToastActivationScheme)
	}
	if !strings.EqualFold(parsed.Host, ToastActivationAuthority) {
		return Activation{}, fmt.Errorf("alerts: activation authority %q is not %q", parsed.Host, ToastActivationAuthority)
	}
	if path := strings.TrimSuffix(parsed.Path, "/"); path != ToastActivationPath && path != "" {
		return Activation{}, fmt.Errorf("alerts: activation path %q is not %q", parsed.Path, ToastActivationPath)
	}
	if len(trimmed) > maxToastLaunchBytes {
		return Activation{}, fmt.Errorf("alerts: activation URI is %d bytes, over the %d bound", len(trimmed), maxToastLaunchBytes)
	}
	values := parsed.Query()
	out := Activation{
		ProfileRoot:  values.Get("profile_root"),
		EventID:      values.Get("event_id"),
		EventKind:    seam.AlertEventKind(values.Get("event_kind")),
		HoldID:       values.Get("hold_id"),
		RunID:        values.Get("run_id"),
		TaskID:       values.Get("task_id"),
		AttemptID:    values.Get("attempt_id"),
		PolicyParkID: values.Get("policy_park_id"), OperationID: values.Get("operation_id"), ConversationID: values.Get("conversation_id"),
		URIBytes: len(trimmed),
	}
	if out.EventID == "" {
		return Activation{}, fmt.Errorf("alerts: activation URI carries no event_id")
	}
	if values.Has("policy_park_id") || values.Has("operation_id") || values.Has("conversation_id") ||
		strings.HasPrefix(out.EventID, "policy-park:") {
		if out.PolicyParkID == "" || out.OperationID == "" || out.ConversationID == "" ||
			out.EventKind != seam.AlertCeilingReached || out.EventID != "policy-park:"+out.PolicyParkID {
			return Activation{}, fmt.Errorf("alerts: activation policy park identity is incomplete or inconsistent")
		}
	}
	if generation := values.Get("hold_generation"); generation != "" {
		parsedGeneration, convErr := strconv.ParseInt(generation, 10, 64)
		if convErr != nil {
			return Activation{}, fmt.Errorf("alerts: activation hold_generation %q does not parse: %w", generation, convErr)
		}
		out.HoldGeneration, out.HoldGenerationSet = parsedGeneration, true
	}
	return out, nil
}
