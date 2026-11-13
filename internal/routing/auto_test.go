package routing

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func listed(ids ...string) []seam.ProviderModel {
	out := make([]seam.ProviderModel, 0, len(ids))
	for _, id := range ids {
		out = append(out, seam.ProviderModel{ID: id})
	}
	return out
}

func autoModels(view AutoView) []string {
	out := make([]string, 0, len(view.Pool.Members))
	for _, m := range view.Pool.Members {
		out = append(out, m.Route.VendorModelID)
	}
	return out
}

// The model IDs the project lead's Claude subscription and Codex account listed on
// 2026-11-05: Auto takes the newest model of each tier-map family, one per
// level, on the chosen account route only.
func TestBuildAutoTakesTheCurrentModelOfEachDeclaredFamily(t *testing.T) {
	route := seam.RouteModelIntent{AccountID: "acct-synthetic", RouteInstanceID: "route-synthetic", RouteTypeID: "RT-SYNTHETIC",
		RouteGeneration: 2, CredentialReference: "cred-synthetic", BillingLaneID: "lane-synthetic", ExecutionMode: seam.ExecutionModeOrdinary,
		PoolID: seam.AutoPoolID}
	claude := listed("claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5", "claude-fable-5-1", "claude-opus-5", "claude-sonnet-5",
		"claude-fable-5", "claude-opus-4-8", "claude-opus-4-7", "claude-sonnet-4-6", "claude-opus-4-6", "claude-opus-4-5-20251101",
		"claude-haiku-4-5-20251001", "claude-sonnet-4-5-20250929")
	view := BuildAuto(route, "obs", "anthropic", claude, nil)
	if got := strings.Join(autoModels(view), " "); view.Cause != "" || got != "claude-haiku-5-5 claude-sonnet-5-5 claude-opus-5-5 claude-fable-5-1" {
		t.Fatalf("claude members = %q (%s)", got, view.Unavailable)
	}
	for level, m := range view.Pool.Members {
		want := route
		want.PoolID, want.VendorModelID, want.ObservationID = "", m.Route.VendorModelID, "obs"
		if m.Route != want || m.LevelOf() != level || m.Effort != EffortAuto {
			t.Fatalf("member %d = %+v", level, m)
		}
	}
	reasons := exclusionReasons(view)
	if reasons["claude-opus-4-8"] != "superseded_by: claude-opus-5-5 (claude-opus 5.5 over 4.8)" ||
		!strings.HasPrefix(reasons["claude-haiku-4-5-20251001"], "superseded_by: claude-haiku-5-5") || len(reasons) != 10 {
		t.Fatalf("excluded = %v", reasons)
	}
	codex := listed("gpt-6.1-sol", "gpt-6-astra", "gpt-6.1-terra", "gpt-6-sol", "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna")
	view = BuildAuto(route, "", "openai", codex, nil)
	if got := strings.Join(autoModels(view), " "); got != "gpt-6-luna gpt-6.1-terra gpt-6.1-sol gpt-6-astra" {
		t.Fatalf("codex members = %q", got)
	}
}

func exclusionReasons(view AutoView) map[string]string {
	out := map[string]string{}
	for _, item := range view.Excluded {
		out[item.ModelID] = item.Reason
	}
	return out
}

// An aggregator lists several current models at one level: the operator's
// vendor preference picks; a family the map does not know is left out and
// named; a level the route lacks is answered by the nearest level.
func TestBuildAutoPicksByVendorPreferenceAndNamesWhatItLeavesOut(t *testing.T) {
	models := listed("anthropic/claude-haiku-5.5", "openai/gpt-6-luna", "google/gemini-3.5-flash", "meta-llama/llama-5-405b",
		"anthropic/claude-fable-5.1")
	view := BuildAuto(seam.RouteModelIntent{PoolID: seam.AutoPoolID}, "", "", models, []string{"openai", "anthropic", "google"})
	if got := strings.Join(autoModels(view), " "); got != "openai/gpt-6-luna anthropic/claude-fable-5.1" {
		t.Fatalf("members = %q", got)
	}
	level0 := view.Levels[0]
	if level0.Vendor != "openai" || len(level0.Candidates) != 3 || view.Levels[1].AnsweredBy != "openai/gpt-6-luna" ||
		view.Levels[2].AnsweredBy != "anthropic/claude-fable-5.1" {
		t.Fatalf("levels = %+v", view.Levels)
	}
	reasons := exclusionReasons(view)
	if !strings.Contains(reasons["google/gemini-3.5-flash"], "openai preferred over google") ||
		reasons["meta-llama/llama-5-405b"] != `not_in_tier_map: "llama-5-405b"` {
		t.Fatalf("excluded = %v", reasons)
	}
	// Nothing the map knows: Auto is off with the reason, never a guess.
	view = BuildAuto(seam.RouteModelIntent{PoolID: seam.AutoPoolID}, "", "", listed("mystery-model-1"), nil)
	if len(view.Pool.Members) != 0 || view.Cause != AutoCauseNoTieredModels {
		t.Fatalf("view = %+v", view)
	}
}

func TestParseModelStripsHostFormsAndReadsTheVersion(t *testing.T) {
	cases := map[string]ModelName{
		"claude-haiku-4-5-20251001":                {Family: "claude-haiku", Version: []int{4, 5}},
		"gpt-6.1-sol":                              {Family: "gpt-*-sol", Version: []int{6, 1}},
		"anthropic/claude-opus-4.8":                {Family: "claude-opus", Version: []int{4, 8}, HostVendor: "anthropic"},
		"accounts/fireworks/models/gemma-4-12b-it": {Family: "gemma-*-12b-it", Version: []int{4}},
		"qwen3.5:35b-a3b":                          {Family: "qwen*", Version: []int{3, 5}},
		"google/gemini-3.5-flash":                  {Family: "gemini-*-flash", Version: []int{3, 5}, HostVendor: "google"},
	}
	for id, want := range cases {
		got := ParseModel(id)
		if got.Family != want.Family || got.HostVendor != want.HostVendor || versionText(got.Version) != versionText(want.Version) {
			t.Errorf("ParseModel(%q) = %+v, want %+v", id, got, want)
		}
	}
}

// The default vendor order is the direct accounts' vendors as added, then the
// map's other vendors alphabetically; a saved order leads, the rest follow.
func TestVendorOrderDefaultAndSaved(t *testing.T) {
	got := EffectiveVendorOrder(nil, []string{"openai", "", "anthropic", "openai"})
	rest := got.Vendors[2:]
	if strings.Join(got.Vendors[:2], ",") != "openai,anthropic" || got.Source != VendorOrderDefault || !sort.StringsAreSorted(rest) ||
		slices.Contains(rest, "openai") || !slices.Contains(rest, "z-ai") {
		t.Fatalf("default = %+v", got)
	}
	if got = EffectiveVendorOrder([]string{"google"}, []string{"anthropic"}); strings.Join(got.Vendors[:3], ",") != "google,anthropic,cloudflare" ||
		got.Source != VendorOrderSaved || slices.Contains(got.Vendors[1:], "google") {
		t.Fatalf("saved = %+v", got)
	}
}
