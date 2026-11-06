package routing

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Auto must never change account, route, credential reference, payer or mode,
// and its two members come from published prices only.
func TestBuildAutoRanksByPublishedPriceOnTheChosenRoute(t *testing.T) {
	route := seam.RouteModelIntent{AccountID: "acct-synthetic", RouteInstanceID: "route-synthetic", RouteTypeID: "RT-SYNTHETIC",
		RouteGeneration: 2, CredentialReference: "cred-synthetic", CredentialGeneration: 3, ConfigurationRevision: 9,
		BillingLaneID: "lane-synthetic", ExecutionMode: seam.ExecutionModeOrdinary, PoolID: seam.AutoPoolID}
	no := false
	models := []seam.ProviderModel{{ID: "mid"}, {ID: "cheap"}, {ID: "dear"}, {ID: "unpriced"},
		{ID: "dearest-but-marked", UnavailableReason: "gormlin: synthetic_mark"},
		{ID: "dearest-no-tools", Capabilities: &seam.ModelCapabilities{ToolCalling: &no}}}
	prices := map[string]ModelPrice{"mid": {InputPerMillion: "3", OutputPerMillion: "15"}, "cheap": {InputPerMillion: "1", OutputPerMillion: "5"},
		"dear": {InputPerMillion: "5", OutputPerMillion: "25"}, "dearest-but-marked": {InputPerMillion: "50", OutputPerMillion: "50"},
		"dearest-no-tools": {InputPerMillion: "50", OutputPerMillion: "50"}}
	view := BuildAuto(route, "obs-synthetic", models, func(id string) ModelPrice {
		if price, ok := prices[id]; ok {
			return price
		}
		return ModelPrice{Reason: "applicable_published_rate_unavailable"}
	})
	if view.Cause != "" || len(view.Pool.Members) != 2 || view.Pool.FallbackEnabled() {
		t.Fatalf("view = %+v, want two members, no fallback", view)
	}
	want := map[PoolRole]string{RoleEfficient: "cheap", RoleCapable: "dear"}
	for _, m := range view.Pool.Members {
		expected := route
		expected.PoolID, expected.VendorModelID, expected.ObservationID = "", m.Route.VendorModelID, "obs-synthetic"
		if m.Route != expected || want[m.Role] != m.Route.VendorModelID || m.Effort != EffortAuto {
			t.Fatalf("member %+v: want %s on the chosen account route", m, want[m.Role])
		}
	}
	reasons := map[string]string{}
	for _, item := range view.Excluded {
		reasons[item.ModelID] = item.Reason
	}
	if !strings.HasPrefix(reasons["unpriced"], ExcludedNoPrice) || !strings.HasPrefix(reasons["dearest-but-marked"], ExcludedUnavailable) ||
		reasons["dearest-no-tools"] != ExcludedNoToolCalling {
		t.Fatalf("excluded = %v", reasons)
	}
	// No published price at all: Auto is off with the exact reason, never a table.
	view = BuildAuto(route, "", []seam.ProviderModel{{ID: "a"}}, func(string) ModelPrice { return ModelPrice{Reason: "no_successful_pricing_snapshot"} })
	if len(view.Pool.Members) != 0 || view.Cause != AutoCauseNoPricedModels || !strings.Contains(view.Unavailable, "no_successful_pricing_snapshot") {
		t.Fatalf("view = %+v, want no members and the exact reason", view)
	}
}

// The state is a wire contract with the decision model: bounded, cut on a
// rune boundary, attachment names and counts only, host notes left out.
func TestStateIsBoundedAndCarriesOnlyNamesOfAttachments(t *testing.T) {
	long := strings.Repeat("é", StateLimitBytes) // 2 bytes per rune
	cmd := seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "host note", HostPromptMetadata: true},
		{Type: seam.ContentBlockText, Text: long},
		{Type: seam.ContentBlockImage, Filename: "shot.png", Data: []byte(`"BYTES"`)},
		{Type: seam.ContentBlockDocument, Filename: "spec.pdf"}, {Type: seam.ContentBlockDocument}}}}
	state := StateFrom(cmd)
	if state.Bytes > StateLimitBytes || state.Bytes != len(state.Text) || !state.Capped || !utf8.ValidString(state.Text) {
		t.Fatalf("state bytes=%d capped=%v valid=%v", state.Bytes, state.Capped, utf8.ValidString(state.Text))
	}
	if strings.Contains(state.Text, "host note") || strings.Contains(state.Text, "BYTES") ||
		!strings.HasSuffix(state.Text, "[Attached: 1 image (shot.png); 2 documents (spec.pdf)]") {
		t.Fatalf("state tail = %q", state.Text[len(state.Text)-80:])
	}
	if state.ImageCount != 1 || state.AttachmentCount != 3 {
		t.Fatalf("counts = %d images, %d attachments", state.ImageCount, state.AttachmentCount)
	}
	if short := StateFromText("hi"); short.Text != "hi" || short.Capped || short.Bytes != 2 {
		t.Fatalf("short state = %+v", short)
	}
}
