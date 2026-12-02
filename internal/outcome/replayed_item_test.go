package outcome

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Jeff, 2026-12-01 13:14: a chat whose history OpenAI refused (HTTP 404 on a
// replayed generated image) read "Check the exact model and route in Admin",
// which was not the problem. A refused history item is named plainly.
func TestReplayedHistoryItemRejectionIsNotAModelOrRouteProblem(t *testing.T) {
	ev := seam.ClassificationEvidence{Phase: seam.PhaseProvider,
		Binding:  &seam.BindingCoordinate{RouteTypeID: "RT-OPENAI-API-HTTP"},
		Evidence: []seam.Evidence{{Source: "openai.responses", ProviderStatus: "404"}},
		Cause:    &seam.UnderlyingCause{Source: "provider.openai", Type: "invalid_request_error", Reason: "replayed_history_item_rejected"}}
	got := presentationMessage(seam.CodeProviderRejected, ev, "fallback")
	if strings.Contains(got, "Check the exact model and route") || !strings.Contains(got, "OpenAI refused an item Gormlin re-sent from this chat's history (HTTP 404).") ||
		!strings.Contains(got, "sending your message again continues this chat") {
		t.Fatalf("message = %q", got)
	}
	ev.Cause.Reason = ""
	if got := presentationMessage(seam.CodeProviderRejected, ev, "fallback"); !strings.Contains(got, "Check the exact model and route in Admin.") {
		t.Fatalf("an unnamed 404 changed wording: %q", got)
	}
}
