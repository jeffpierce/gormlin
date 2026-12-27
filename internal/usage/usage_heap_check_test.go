package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Checks for TestUsageHeap that read the two recent readers back against the
// fixture rows. They run outside the measurement.

// heapExpectedAccount lists the n newest non-compaction attempts whose
// effective account (route model first) is account, from the fixture rows.
func heapExpectedAccount(rows []heapRow, account seam.OpaqueID, n int) []seam.OpaqueID {
	var on []heapRow
	for _, row := range rows {
		if row.account == account && row.purpose == "" {
			on = append(on, row)
		}
	}
	sort.Slice(on, func(i, j int) bool {
		if !on[i].admittedAt.Equal(on[j].admittedAt) {
			return on[i].admittedAt.After(on[j].admittedAt)
		}
		return on[i].attemptID > on[j].attemptID
	})
	if len(on) > n {
		on = on[:n]
	}
	ids := make([]seam.OpaqueID, len(on))
	for i, row := range on {
		ids[i] = row.attemptID
	}
	return ids
}

// heapCheckAccounts compares each account's complete RecentAccountAttempts
// list with the order derived from the fixture rows (effective account: route
// model first), so a reader that ignores the selected route model fails: the
// rows the route model moved off their binding account are checked by id and by
// the account they come back under, wherever they sit in the list.
func heapCheckAccounts(t *testing.T, s *Store, rows []heapRow) {
	t.Helper()
	ctx := context.Background()
	accounts := []seam.OpaqueID{"acct-1", "acct-2", "acct-3"}
	got := map[seam.OpaqueID][]seam.UsageAttemptView{}
	index := map[seam.OpaqueID]map[seam.OpaqueID]int{}
	for _, account := range accounts {
		want := heapExpectedAccount(rows, account, heapRows)
		views, err := s.RecentAccountAttempts(ctx, account, heapRows+1)
		if err != nil {
			t.Fatalf("usage-heap: recent account attempts %s: %v", account, err)
		}
		got[account], index[account] = views, map[seam.OpaqueID]int{}
		if len(views) != len(want) {
			t.Errorf("usage-heap: account %s rows=%d want=%d", account, len(views), len(want))
		}
		for i, view := range views {
			index[account][view.Attribution.AttemptID] = i
			if i < len(want) && view.Attribution.AttemptID != want[i] {
				t.Errorf("usage-heap: account %s row %d=%s want=%s", account, i, view.Attribution.AttemptID, want[i])
				break
			}
		}
		newest, err := s.RecentAccountAttempts(ctx, account, 6)
		if err != nil {
			t.Fatalf("usage-heap: newest account attempts %s: %v", account, err)
		}
		if len(want) > 6 {
			want = want[:6]
		}
		if len(newest) != len(want) {
			t.Errorf("usage-heap: account %s limit 6 rows=%d want=%d", account, len(newest), len(want))
		}
		for i := 0; i < len(newest) && i < len(want); i++ {
			if newest[i].Attribution.AttemptID != want[i] {
				t.Errorf("usage-heap: account %s newest row %d=%s want=%s", account, i, newest[i].Attribution.AttemptID, want[i])
			}
		}
	}
	redirected, newest := 0, seam.OpaqueID("")
	for _, row := range rows {
		if row.purpose != "" || row.account == row.bindingAccount {
			continue
		}
		redirected++
		if row.bindingAccount == "acct-1" && row.attemptID > newest {
			newest = row.attemptID
		}
		if _, ok := index[row.bindingAccount][row.attemptID]; ok {
			t.Errorf("usage-heap: %s is listed under binding account %s, its route model moved it to %s", row.attemptID, row.bindingAccount, row.account)
		}
		at, ok := index[row.account][row.attemptID]
		if !ok {
			t.Errorf("usage-heap: %s is missing under route model account %s", row.attemptID, row.account)
			continue
		}
		a := got[row.account][at].Attribution
		if a.SelectedRouteModel == nil || a.SelectedRouteModel.AccountID != row.account || a.SelectedBinding.AccountID != row.bindingAccount {
			t.Errorf("usage-heap: %s came back without its route model account %s over binding account %s", row.attemptID, row.account, row.bindingAccount)
		}
	}
	if redirected == 0 || newest == "" {
		t.Errorf("usage-heap: route-model account precedence is not exercised by the data (redirected=%d)", redirected)
	}
	t.Logf("usage-heap: account lists acct-1=%d acct-2=%d acct-3=%d redirected_rows=%d newest_acct-1_binding_redirected=%s",
		len(got["acct-1"]), len(got["acct-2"]), len(got["acct-3"]), redirected, newest)
}

// heapScribble writes through every pointer, slice and nested struct of a
// returned view that the fixture fills, and returns how many it wrote. A
// reader that returns a shallow copy lets these writes reach the store.
func heapScribble(v *seam.UsageAttemptView) int {
	writes := 0
	set := func(p *int64) {
		if p != nil {
			*p = -7
			writes++
		}
	}
	set(v.Counters.InputTokens)
	set(v.Counters.CacheReadTokens)
	set(v.Attribution.ContextWindowTokens)
	if o := v.LastObservation; o != nil {
		set(o.Counters.OutputTokens)
		if o.Last != nil {
			set(o.Last.InputTokens)
		}
		if len(o.RawFacts) > 0 {
			o.RawFacts[0] = 'X'
			writes++
		}
		if o.Allowance != nil && o.Allowance.FiveHour != nil {
			o.Allowance.FiveHour.Utilization, o.Allowance.FiveHour.Status = 9.5, "scribbled"
			writes++
		}
	}
	if v.ProviderSession != nil {
		v.ProviderSession.ProviderSessionID = "scribbled"
		writes++
	}
	if v.EffectAt != nil {
		*v.EffectAt = time.Time{}
		writes++
	}
	if rm := v.Attribution.SelectedRouteModel; rm != nil {
		rm.AccountID = "scribbled"
		writes++
	}
	return writes
}

// heapCheckReader reads, snapshots each view as JSON, scribbles through the
// returned views, reads again and requires the snapshots back. It returns the
// number of writes so the caller can see the check was not vacuous.
func heapCheckReader(t *testing.T, name string, read func() ([]seam.UsageAttemptView, error)) int {
	t.Helper()
	first, err := read()
	if err != nil || len(first) == 0 {
		t.Fatalf("usage-heap: %s read for detachment: rows=%d err=%v", name, len(first), err)
	}
	before := make([][]byte, len(first))
	for i := range first {
		if before[i], err = json.Marshal(first[i]); err != nil {
			t.Fatalf("usage-heap: %s snapshot row %d: %v", name, i, err)
		}
	}
	writes := 0
	for i := range first {
		writes += heapScribble(&first[i])
	}
	if writes < len(first) {
		t.Fatalf("usage-heap: %s scribbled %d writes over %d rows; the detachment check would be vacuous", name, writes, len(first))
	}
	again, err := read()
	if err != nil || len(again) != len(first) {
		t.Fatalf("usage-heap: %s reread rows=%d want=%d err=%v", name, len(again), len(first), err)
	}
	for i := range again {
		raw, err := json.Marshal(again[i])
		if err != nil {
			t.Fatalf("usage-heap: %s reread marshal row %d: %v", name, i, err)
		}
		if !bytes.Equal(raw, before[i]) {
			t.Errorf("usage-heap: %s row %d (%s) shares store-owned data: a write through the returned view reached the next read",
				name, i, again[i].Attribution.AttemptID)
		}
	}
	return writes
}

// heapCheckDetached proves every recent reader hands back data the caller
// owns, down to the values behind existing counter pointers.
func heapCheckDetached(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	total := heapCheckReader(t, "LatestConversationAttempt", func() ([]seam.UsageAttemptView, error) {
		view, err := s.LatestConversationAttempt(ctx, heapConversation)
		if err != nil || view == nil {
			return nil, err
		}
		return []seam.UsageAttemptView{*view}, nil
	})
	total += heapCheckReader(t, "RecentConversationAttempts", func() ([]seam.UsageAttemptView, error) {
		return s.RecentConversationAttempts(ctx, heapConversation, 40)
	})
	for _, account := range []seam.OpaqueID{"acct-1", "acct-3"} {
		total += heapCheckReader(t, "RecentAccountAttempts "+string(account), func() ([]seam.UsageAttemptView, error) {
			return s.RecentAccountAttempts(ctx, account, 40)
		})
	}
	t.Logf("usage-heap: detached recent reads hold for conversation and account writes=%d", total)
}
