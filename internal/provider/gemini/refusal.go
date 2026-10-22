package gemini

import (
	"github.com/jeffpierce/gormlin/internal/provider"
)

// refuse names a local pre-effect refusal with a stable reason code. The code
// reaches the receipt (cause_reason) and selects the fixed user sentence in
// internal/outcome; the request was never sent.
func refuse(reason string) error { return provider.Refuse("gemini", reason) }

// refuseDetail adds Gormlin-authored diagnostic detail (sizes, media types,
// block kinds; never transcript or provider text) for the preflight log line.
func refuseDetail(reason, detail string) error {
	return &provider.RequestRefusal{Provider: "gemini", Reason: reason, Detail: detail}
}
