package routing

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

func member(model string, level int, effort string) Member {
	return Member{Level: LevelPtr(level), Effort: effort, Route: seam.RouteModelIntent{AccountID: "acct-" + seam.OpaqueID(model),
		RouteInstanceID: "route-" + seam.OpaqueID(model), RouteTypeID: "RT-X", CredentialReference: "cred",
		BillingLaneID: "payer", VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}}
}

func samplePool() Pool {
	return Pool{Name: "work", Members: []Member{member("quick", 0, EffortAuto),
		member("std", 1, EffortAuto), member("deep", 3, "xhigh")}}
}

func TestPickPrefersImageCapableMembers(t *testing.T) {
	pool := Pool{Name: "p", Members: []Member{member("text-only", 2, ""), member("vision", 2, "")}}
	noImage := func(i int) bool { return i == 0 }
	d, _ := Pick(pool, 2, "", 1, noImage)
	if d.Chosen != 1 || !strings.HasSuffix(d.Selection, suffixImageFilter) {
		t.Fatalf("image turn must skip the member that reports no image input: %+v", d)
	}
	d, _ = Pick(pool, 2, "", 1, func(int) bool { return true })
	if d.Chosen != 0 || !strings.HasSuffix(d.Selection, suffixNoImage) {
		t.Fatalf("all-no-image pool must still choose by order and say so: %+v", d)
	}
	d, _ = Pick(pool, 2, "", 0, func(int) bool { t.Fatal("modalities read without images"); return true })
	if d.Chosen != 0 {
		t.Fatalf("no images, no filter: %+v", d)
	}
	// No member at the decided level: the nearest level answers (the lower on a tie) and says so.
	pool = Pool{Name: "p", Members: []Member{member("low", 0, EffortAuto), member("high", 3, EffortAuto)}}
	for level, want := range []int{0, 0, 1, 1} {
		d, _ = Pick(pool, level, "xhigh", 0, nil)
		exact := d.Selection == SelectLevelMember
		if d.Chosen != want || exact != (level == 0 || level == 3) {
			t.Fatalf("level %d: %+v, want member %d", level, d, want)
		}
	}
	// Effort "auto" is the effort the decision model judged, whatever the level.
	if d.Effort != "xhigh" || d.EffortSource != EffortAuto || d.JudgedEffort != "xhigh" {
		t.Fatalf("auto effort = %q (%s)", d.Effort, d.EffortSource)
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
	// gormlin:189: removing a pool already gone succeeds; editing it is a typed not-found.
	if err = store.Delete(ctx, saved.ID); err != nil {
		t.Fatalf("deleting a pool already gone: %v", err)
	}
	var typed seam.TypedError
	if _, err = store.Save(ctx, saved); !errors.As(err, &typed) || typed.Code != seam.CodeConfigItemMissing {
		t.Fatalf("editing a deleted pool = %v, want %s", err, seam.CodeConfigItemMissing)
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
		"on_failure must be":            {Name: "f", OnFailure: "retry", Members: []Member{member("m", 0, "")}},
		"choose a level":                {Name: "t", Members: []Member{member("m", 4, "")}},
		"choose a level from":           {Name: "u", Members: []Member{{Route: member("m", 0, "").Route}}},
		"exact account":                 {Name: "i", Members: []Member{{}}},
		"pool name must be":             {Name: " ", Members: []Member{member("m", 0, "")}},
		"effort":                        {Name: "e", Members: []Member{member("m", 0, "bad level\n")}},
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

// A pool saved with the old tiers keeps its meaning: quick, standard (or
// untagged) and deep read as levels 0, 1 and 2, reported once per pool.
func TestLegacyTiersReadAsLevels(t *testing.T) {
	store := newTestStore(t)
	route := member("m", 0, "").Route
	legacy := map[string]any{"pools": []map[string]any{{"pool_id": "pool-old", "name": "old", "members": []map[string]any{
		{"route_model": route, "tier": "quick"}, {"route_model": route}, {"route_model": route, "tier": "deep"}}}}}
	if err := store.sec.Write(sectionName, legacy); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		pools, err := store.List(context.Background())
		if err != nil || len(pools) != 1 || len(pools[0].Members) != 3 {
			t.Fatalf("pools = %+v, err = %v", pools, err)
		}
		for i, want := range []int{0, 1, 2} {
			if got := pools[0].Members[i].LevelOf(); got != want {
				t.Fatalf("member %d level = %d, want %d", i, got, want)
			}
		}
	}
	if len(store.legacyReported) != 1 || !store.legacyReported["pool-old"] {
		t.Fatalf("reported = %v, want the pool once", store.legacyReported)
	}
}

// The vendor preference lives beside the pools in one section: saving either
// keeps the other, and a bad vendor name is refused with the cause.
func TestVendorOrderSurvivesPoolEdits(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	if err := store.SaveVendorOrder(ctx, []string{"openai", "anthropic"}); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Save(ctx, samplePool())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if order, _ := store.SavedVendorOrder(ctx); strings.Join(order, ",") != "openai,anthropic" {
		t.Fatalf("vendor order after pool edits = %v", order)
	}
	if err = store.SaveVendorOrder(ctx, []string{"OpenAI"}); err == nil || !strings.Contains(err.Error(), "lowercase") {
		t.Fatalf("bad vendor: %v", err)
	}
}
