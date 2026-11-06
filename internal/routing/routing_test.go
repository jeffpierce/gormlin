package routing

import (
	"context"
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
	d, _ := Pick(pool, 2, 1, noImage)
	if d.Chosen != 1 || !strings.HasSuffix(d.Selection, suffixImageFilter) {
		t.Fatalf("image turn must skip the member that reports no image input: %+v", d)
	}
	d, _ = Pick(pool, 2, 1, func(int) bool { return true })
	if d.Chosen != 0 || !strings.HasSuffix(d.Selection, suffixNoImage) {
		t.Fatalf("all-no-image pool must still choose by order and say so: %+v", d)
	}
	d, _ = Pick(pool, 2, 0, func(int) bool { t.Fatal("modalities read without images"); return true })
	if d.Chosen != 0 {
		t.Fatalf("no images, no filter: %+v", d)
	}
	// No member at the decided level: the nearest level answers (the lower on a tie) and says so.
	pool = Pool{Name: "p", Members: []Member{member("low", 0, EffortAuto), member("high", 3, EffortAuto)}}
	for level, want := range []int{0, 0, 1, 1} {
		d, _ = Pick(pool, level, 0, nil)
		exact := d.Selection == SelectLevelMember
		if d.Chosen != want || exact != (level == 0 || level == 3) {
			t.Fatalf("level %d: %+v, want member %d", level, d, want)
		}
	}
	if d.Effort != "high" {
		t.Fatalf("level 3 auto effort = %q", d.Effort)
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
