package routing

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

func member(model string, tier PoolTier, effort string) Member {
	return Member{Tier: tier, Effort: effort, Route: seam.RouteModelIntent{AccountID: "acct-" + seam.OpaqueID(model),
		RouteInstanceID: "route-" + seam.OpaqueID(model), RouteTypeID: "RT-X", CredentialReference: "cred",
		BillingLaneID: "payer", VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}}
}

func samplePool() Pool {
	return Pool{Name: "work", Members: []Member{member("quick", TierQuick, EffortAuto),
		member("std", "", EffortAuto), member("deep", TierDeep, "xhigh")}}
}

func TestChooseRules(t *testing.T) {
	long := LongChars
	cases := []struct {
		name       string
		sig        Signals
		wantMember int
		wantRule   string
		wantEffort string
		wantSource string
	}{
		{"deep hint wins over short length", Signals{MessageChars: 5, Hint: "deep"}, 2, RuleHintDeep, "xhigh", "pool"},
		{"quick hint wins over documents", Signals{MessageChars: 5000, DocumentCount: 2, Hint: "quick"}, 0, RuleHintQuick, "low", EffortAuto},
		{"long message goes deep", Signals{MessageChars: long}, 2, RuleLongOrFiles, "xhigh", "pool"},
		{"just under long stays standard", Signals{MessageChars: long - 1}, 1, RuleDefault, "medium", EffortAuto},
		{"any document goes deep", Signals{MessageChars: 10, DocumentCount: 1}, 2, RuleLongOrFiles, "xhigh", "pool"},
		{"continuation goes quick", Signals{MessageChars: 900, Continuation: true}, 0, RuleContinuation, "low", EffortAuto},
		{"short plain goes quick", Signals{MessageChars: ShortChars}, 0, RuleShortPlain, "low", EffortAuto},
		{"short with an image is standard", Signals{MessageChars: 10, ImageCount: 1}, 1, RuleDefault, "medium", EffortAuto},
		{"mid length is standard", Signals{MessageChars: ShortChars + 1}, 1, RuleDefault, "medium", EffortAuto},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Choose(samplePool(), tc.sig, nil)
			if err != nil {
				t.Fatal(err)
			}
			if d.Chosen != tc.wantMember || d.Rule != tc.wantRule || d.Effort != tc.wantEffort || d.EffortSource != tc.wantSource {
				t.Fatalf("got member=%d rule=%s effort=%s/%s, want member=%d rule=%s effort=%s/%s",
					d.Chosen, d.Rule, d.Effort, d.EffortSource, tc.wantMember, tc.wantRule, tc.wantEffort, tc.wantSource)
			}
			if len(d.Order) != 3 || d.Order[0] != d.Chosen {
				t.Fatalf("fallback order must lead with the choice and keep every member: %v", d.Order)
			}
		})
	}
}

func TestChooseTieBreaksByPoolOrderAndRunsOfTierlessMembers(t *testing.T) {
	pool := Pool{Name: "p", Members: []Member{member("first", "", ""), member("second", "", "")}}
	d, _ := Choose(pool, Signals{MessageChars: 500}, nil)
	if d.Chosen != 0 || d.Effort != "" || d.EffortSource != "" {
		t.Fatalf("equal members must resolve to the first, with inherited effort: %+v", d)
	}
	// No standard member: a standard turn falls to the first member and says so.
	pool = Pool{Name: "p", Members: []Member{member("q", TierQuick, ""), member("d", TierDeep, "")}}
	d, _ = Choose(pool, Signals{MessageChars: 500}, nil)
	if d.Chosen != 0 || d.Rule != RuleDefault+suffixNoTier {
		t.Fatalf("unmatched tier must fall to member 1 and say so: %+v", d)
	}
}

func TestChoosePrefersImageCapableMembers(t *testing.T) {
	pool := Pool{Name: "p", Members: []Member{member("text-only", TierStandard, ""), member("vision", TierStandard, "")}}
	noImage := func(i int) bool { return i == 0 }
	d, _ := Choose(pool, Signals{MessageChars: 500, ImageCount: 1}, noImage)
	if d.Chosen != 1 || !strings.HasSuffix(d.Rule, suffixImageFilter) {
		t.Fatalf("image turn must skip the member that reports no image input: %+v", d)
	}
	d, _ = Choose(pool, Signals{MessageChars: 500, ImageCount: 1}, func(int) bool { return true })
	if d.Chosen != 0 || !strings.HasSuffix(d.Rule, suffixNoImage) {
		t.Fatalf("all-no-image pool must still choose by order and say so: %+v", d)
	}
	d, _ = Choose(pool, Signals{MessageChars: 500}, func(int) bool { t.Fatal("modalities read without images"); return true })
	if d.Chosen != 0 {
		t.Fatalf("no images, no filter: %+v", d)
	}
}

func TestHintsAreWholeLeadingWords(t *testing.T) {
	for text, want := range map[string]string{"/deep fix it": "deep", "  /QUICK now": "quick", "/deeper": "", "please /deep": "", "/deep": "deep"} {
		if got := hintOf(text); got != want {
			t.Errorf("hintOf(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestSignalsNeverCarryText(t *testing.T) {
	cmd := seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "/deep héllo"}, {Type: seam.ContentBlockImage}, {Type: seam.ContentBlockDocument}}}}
	cmd.Origin = &seam.AcceptedOrigin{Work: &seam.AcceptedWorkOrigin{}}
	got := SignalsFrom(cmd)
	if got != (Signals{MessageChars: 11, ImageCount: 1, DocumentCount: 1, Continuation: true, Hint: "deep"}) {
		t.Fatalf("signals: %+v", got)
	}
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(settingsfile.New(files, nil), nil)
}

func TestPoolRoundTripsThroughSettings(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	saved, err := store.Save(ctx, samplePool())
	if err != nil || saved.ID == "" {
		t.Fatalf("save: %+v %v", saved, err)
	}
	got, found, err := store.Get(ctx, saved.ID)
	if err != nil || !found || got.Name != "work" || len(got.Members) != 3 || got.Members[2].Effort != "xhigh" ||
		got.Members[0].Route.VendorModelID != "quick" || got.OnFailure != "" {
		t.Fatalf("round trip lost data: %+v found=%v err=%v", got, found, err)
	}
	saved.OnFailure = OnFailureNext
	saved.Members = saved.Members[:2]
	if _, err = store.Save(ctx, saved); err != nil {
		t.Fatal(err)
	}
	// A second store over the same settings.json sees the edit: Admin and the message authority share it.
	pools, _ := store.List(ctx)
	if len(pools) != 1 || !pools[0].FallbackEnabled() || len(pools[0].Members) != 2 {
		t.Fatalf("edit not stored: %+v", pools)
	}
	if err = store.Delete(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if pools, _ = store.List(ctx); len(pools) != 0 {
		t.Fatalf("delete left %+v", pools)
	}
	if err = store.Delete(ctx, saved.ID); err == nil {
		t.Fatal("deleting a missing pool must say so")
	}
}

func TestSaveRefusesBadPoolsWithTheCause(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	if _, err := store.Save(ctx, samplePool()); err != nil {
		t.Fatal(err)
	}
	dup := samplePool()
	bad := map[string]Pool{
		"another pool is already named": dup,
		"needs 1-16 members":            {Name: "empty"},
		"on_failure must be":            {Name: "f", OnFailure: "retry", Members: []Member{member("m", "", "")}},
		"tier":                          {Name: "t", Members: []Member{member("m", "huge", "")}},
		"exact account":                 {Name: "i", Members: []Member{{}}},
		"pool name must be":             {Name: " ", Members: []Member{member("m", "", "")}},
		"effort":                        {Name: "e", Members: []Member{member("m", "", "bad level\n")}},
	}
	for want, pool := range bad {
		if _, err := store.Save(ctx, pool); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
	if pools, _ := store.List(ctx); len(pools) != 1 {
		t.Fatalf("refused saves must change nothing: %+v", pools)
	}
}
