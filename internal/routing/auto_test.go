package routing

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func released(day int) *time.Time {
	at := time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)
	return &at
}

// Auto must never change account, route, credential reference, payer or mode;
// its members are the newest model of each price group, cheapest first.
func TestBuildAutoGroupsByPublishedPriceOnTheChosenRoute(t *testing.T) {
	route := seam.RouteModelIntent{AccountID: "acct-synthetic", RouteInstanceID: "route-synthetic", RouteTypeID: "RT-SYNTHETIC",
		RouteGeneration: 2, CredentialReference: "cred-synthetic", CredentialGeneration: 3, ConfigurationRevision: 9,
		BillingLaneID: "lane-synthetic", ExecutionMode: seam.ExecutionModeOrdinary, PoolID: seam.AutoPoolID}
	no := false
	models := []seam.ProviderModel{{ID: "mid-old", ReleasedAt: released(1)}, {ID: "mid-new", ReleasedAt: released(9)},
		{ID: "cheap"}, {ID: "dear"}, {ID: "dearest"}, {ID: "unpriced"},
		{ID: "marked", UnavailableReason: "gormlin: synthetic_mark"},
		{ID: "no-tools", Capabilities: &seam.ModelCapabilities{ToolCalling: &no}}}
	prices := map[string]ModelPrice{"cheap": {InputPerMillion: "1", OutputPerMillion: "5"},
		"mid-old": {InputPerMillion: "3", OutputPerMillion: "15"}, "mid-new": {InputPerMillion: "3", OutputPerMillion: "15"},
		"dear": {InputPerMillion: "5", OutputPerMillion: "25"}, "dearest": {InputPerMillion: "10", OutputPerMillion: "50"},
		"marked": {InputPerMillion: "90", OutputPerMillion: "90"}, "no-tools": {InputPerMillion: "90", OutputPerMillion: "90"}}
	priceOf := func(id string) ModelPrice {
		if price, ok := prices[id]; ok {
			return price
		}
		return ModelPrice{Reason: "applicable_published_rate_unavailable"}
	}
	view := BuildAuto(route, "obs-synthetic", models, priceOf)
	want := []string{"cheap", "mid-new", "dear", "dearest"}
	if view.Cause != "" || len(view.Pool.Members) != 4 || view.Pool.FallbackEnabled() || len(view.Groups) != 4 {
		t.Fatalf("view = %+v, want four members, no fallback", view)
	}
	for level, m := range view.Pool.Members {
		expected := route
		expected.PoolID, expected.VendorModelID, expected.ObservationID = "", want[level], "obs-synthetic"
		if m.Route != expected || m.LevelOf() != level || m.Effort != EffortAuto {
			t.Fatalf("member %d = %+v, want %s on the chosen account route", level, m, want[level])
		}
	}
	reasons := map[string]string{}
	for _, item := range view.Excluded {
		reasons[item.ModelID] = item.Reason
	}
	if !strings.HasPrefix(reasons["unpriced"], ExcludedNoPrice) || !strings.HasPrefix(reasons["marked"], ExcludedUnavailable) ||
		reasons["no-tools"] != ExcludedNoToolCalling {
		t.Fatalf("excluded = %v", reasons)
	}
	// Two models at one price with no single newest release date: Auto holds, it invents no tiebreak.
	prices["mid-new"] = prices["mid-old"]
	models[1].ReleasedAt = nil
	view = BuildAuto(route, "", models, priceOf)
	if len(view.Pool.Members) != 0 || view.Cause != AutoCauseGroupAmbiguous || !strings.Contains(view.Unavailable, "mid-new") {
		t.Fatalf("view = %+v, want the ambiguous group named", view)
	}
	// No published price at all: Auto is off with the exact reason, never a table.
	view = BuildAuto(route, "", []seam.ProviderModel{{ID: "a"}}, func(string) ModelPrice { return ModelPrice{Reason: "no_successful_pricing_snapshot"} })
	if len(view.Pool.Members) != 0 || view.Cause != AutoCauseNoPricedModels || !strings.Contains(view.Unavailable, "no_successful_pricing_snapshot") {
		t.Fatalf("view = %+v, want no members and the exact reason", view)
	}
}

// With k price groups, level i must answer with group round(i*(k-1)/3).
func TestAutoLevelsMapToPriceGroups(t *testing.T) {
	for k := 1; k <= 7; k++ {
		var models []seam.ProviderModel
		for g := 0; g < k; g++ {
			models = append(models, seam.ProviderModel{ID: fmt.Sprintf("g%d", g)})
		}
		view := BuildAuto(seam.RouteModelIntent{PoolID: seam.AutoPoolID}, "", models, func(id string) ModelPrice {
			var g int
			fmt.Sscanf(id, "g%d", &g)
			return ModelPrice{InputPerMillion: fmt.Sprint(g + 1), OutputPerMillion: "0"}
		})
		for level := 0; level < Levels; level++ {
			d, err := Pick(view.Pool, level, 0, nil)
			want := fmt.Sprintf("g%d", int(math.Round(float64(level*(k-1))/3)))
			if err != nil || view.Pool.Members[d.Chosen].Route.VendorModelID != want {
				t.Fatalf("k=%d level %d: got %+v, want %s", k, level, d, want)
			}
		}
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
