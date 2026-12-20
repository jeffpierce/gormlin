package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSubscriptionFileInputAndQuota(t *testing.T) {
	part, err := subscriptionFilePart(seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: "application/pdf", Filename: "paper.pdf", Size: 3, Data: json.RawMessage(`{"encoding":"base64","data":"UERG"}`)})
	if err != nil {
		t.Fatal(err)
	}
	prepared := `{"model":"gpt-6.3-astra","messages":[{"role":"user","parts":[{"type":"file","filename":"` + part.Filename + `","file_data":"` + part.FileData + `"}]}]}`
	raw, err := encodeSubscriptionResponsesRequest([]byte(prepared))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"type":"input_file"`) || !strings.Contains(string(raw), `"file_data":"data:application/pdf;base64,UERG"`) {
		t.Fatalf("file missing: %s", raw)
	}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{RouteTypeID: SubscriptionRouteType}}
	limited := streamFailure{Source: "openai.subscription.responses", Code: "subscription_sharing_usage_limit_exceeded"}.typedFor(req)
	if limited.Code != seam.CodeRateLimited || limited.Retryability != seam.RetryNever || !strings.Contains(limited.Message, "Settings") {
		t.Fatalf("quota: %+v", limited)
	}
}
