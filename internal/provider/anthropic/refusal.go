package anthropic

import "github.com/jeffpierce/gormlin/internal/provider"

// refuseDetail names a local pre-effect refusal with its stable reason code
// (internal/outcome/presentation_refusal.go words it for the user) plus
// Gormlin-authored detail for the preflight warning log. Detail carries sizes,
// media types and block kinds only, never transcript or provider text.
func refuseDetail(reason, detail string) error {
	return &provider.RequestRefusal{Provider: "anthropic", Reason: reason, Detail: detail}
}
