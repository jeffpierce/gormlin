package palace

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var retentionModels = []string{"nomic", "nomic:latest", "bge-m3", "mxbai:latest", "mxbai", "other", ""}

// retentionStamps is a small pool so many receipts tie on time, plus unparseable stamps.
func retentionStamps() []string {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	out := []string{"", "not-a-time"}
	for i := 0; i < 12; i++ {
		out = append(out, base.Add(time.Duration(i)*time.Minute).Format(time.RFC3339Nano))
	}
	return out
}

func randomReceipts(rng *rand.Rand, n int, prefix string) map[string]semanticEmbeddingReceipt {
	stamps := retentionStamps()
	dims := []int{0, 384, 768, 1024}
	schemes := []string{"", "plain", "search_document"}
	out := make(map[string]semanticEmbeddingReceipt, n)
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("%s%d", prefix, rng.Intn(n*3+1))
		if i%7 == 0 {
			key = receiptKeyFor(&seam.WriterStamp{Kind: "agent", Principal: "p"}, key)
		}
		out[key] = semanticEmbeddingReceipt{
			CommandID: key, Database: "d", MemoryID: int64(i),
			Profile: seam.PalaceEmbeddingProfile{
				Model: retentionModels[rng.Intn(len(retentionModels))], InputScheme: schemes[rng.Intn(len(schemes))],
				Dimensions: dims[rng.Intn(len(dims))], ConfigRevision: uint64(rng.Intn(3)),
			},
			SavedAt: stamps[rng.Intn(len(stamps))],
			Writer:  &seam.WriterStamp{Kind: "agent", Principal: fmt.Sprintf("w%d", i)},
		}
	}
	return out
}

func deepCopyReceipts(in map[string]semanticEmbeddingReceipt) map[string]semanticEmbeddingReceipt {
	if in == nil {
		return nil
	}
	out := make(map[string]semanticEmbeddingReceipt, len(in))
	for k, v := range in {
		if v.Writer != nil {
			w := *v.Writer
			v.Writer = &w
		}
		out[k] = v
	}
	return out
}

// pinsOf resolves PinnedCohortFromStore over a store whose engines hold the given
// receipt maps, for every spelling in models.
func pinsOf(parts []map[string]semanticEmbeddingReceipt, models []string) map[string]string {
	engines := map[string]*snapshotData{}
	for i, part := range parts {
		engines[fmt.Sprintf("e%d", i)] = &snapshotData{EmbeddingReceipts: part}
	}
	store := pinStore(engines)
	out := map[string]string{}
	for _, m := range models {
		cohort, source := PinnedCohortFromStore(store, m)
		out[m] = fmt.Sprintf("%+v|%s", cohort, source)
	}
	return out
}

func retentionQueryModels() []string {
	return append(append([]string{}, retentionModels...), "zzz-absent", "zzz-absent:latest")
}

func TestRetainEmbeddingReceiptsKeepsPinnedSelection(t *testing.T) {
	droppedSomething := 0
	for seed := int64(1); seed <= 400; seed++ {
		rng := rand.New(rand.NewSource(seed))
		parts := 1 + rng.Intn(3)
		var full, kept []map[string]semanticEmbeddingReceipt
		for p := 0; p < parts; p++ {
			in := randomReceipts(rng, []int{0, 1, 5, 40, 64, 65, 120, 300}[rng.Intn(8)], fmt.Sprintf("p%d-", p))
			before := deepCopyReceipts(in)
			out, keptN, droppedN := retainEmbeddingReceipts(in)
			if !reflect.DeepEqual(in, before) {
				t.Fatalf("seed %d: input map was modified", seed)
			}
			if keptN != len(out) || keptN+droppedN != len(in) {
				t.Fatalf("seed %d: counts kept=%d dropped=%d out=%d in=%d", seed, keptN, droppedN, len(out), len(in))
			}
			for k, v := range out {
				if orig, ok := in[k]; !ok || !reflect.DeepEqual(orig, v) {
					t.Fatalf("seed %d: kept %q is not an input receipt", seed, k)
				}
			}
			again, againKept, againDropped := retainEmbeddingReceipts(out)
			if againDropped != 0 || againKept != len(out) || !reflect.DeepEqual(again, out) {
				t.Fatalf("seed %d: not idempotent (dropped %d more)", seed, againDropped)
			}
			if droppedN == 0 {
				if len(in) > 0 && reflect.ValueOf(out).Pointer() != reflect.ValueOf(in).Pointer() {
					t.Fatalf("seed %d: nothing dropped but a new map was returned", seed)
				}
			} else {
				droppedSomething++
				if reflect.ValueOf(out).Pointer() == reflect.ValueOf(in).Pointer() {
					t.Fatalf("seed %d: dropped %d but returned the input map", seed, droppedN)
				}
			}
			full, kept = append(full, in), append(kept, out)
		}
		want, got := pinsOf(full, retentionQueryModels()), pinsOf(kept, retentionQueryModels())
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("seed %d: pinned selection changed\nfull: %v\nkept: %v", seed, want, got)
		}
	}
	if droppedSomething < 50 {
		t.Fatalf("only %d of the generated sets dropped anything; the test is not exercising the rule", droppedSomething)
	}
}

func TestRetainEmbeddingReceiptsKeepsNewest64AndBoundsSize(t *testing.T) {
	for seed := int64(1); seed <= 100; seed++ {
		rng := rand.New(rand.NewSource(seed))
		in := randomReceipts(rng, 200+rng.Intn(200), "k")
		out, _, _ := retainEmbeddingReceipts(in)
		type rec struct {
			key string
			at  time.Time
		}
		var all []rec
		models := map[string]bool{}
		for k, v := range in {
			at, _ := time.Parse(time.RFC3339Nano, v.SavedAt)
			all = append(all, rec{k, at})
			models[canonicalEmbeddingModel(v.Profile.Model)] = true
		}
		sort.Slice(all, func(i, j int) bool {
			if !all[i].at.Equal(all[j].at) {
				return all[i].at.After(all[j].at)
			}
			return all[i].key > all[j].key
		})
		for _, r := range all[:receiptDebugTail] {
			if _, ok := out[r.key]; !ok {
				t.Fatalf("seed %d: newest-%d receipt %q was dropped", seed, receiptDebugTail, r.key)
			}
		}
		if len(out) > receiptDebugTail+len(models) {
			t.Fatalf("seed %d: kept %d, more than %d tail + %d models", seed, len(out), receiptDebugTail, len(models))
		}
	}
}

func TestRetainEmbeddingReceiptsWithinRuleReturnsSameMap(t *testing.T) {
	var nilMap map[string]semanticEmbeddingReceipt
	if out, k, d := retainEmbeddingReceipts(nilMap); out != nil || k != 0 || d != 0 {
		t.Fatalf("nil: got %v %d %d", out, k, d)
	}
	empty := map[string]semanticEmbeddingReceipt{}
	out, k, d := retainEmbeddingReceipts(empty)
	if reflect.ValueOf(out).Pointer() != reflect.ValueOf(empty).Pointer() || k != 0 || d != 0 {
		t.Fatalf("empty: got %d %d", k, d)
	}
	for seed := int64(1); seed <= 100; seed++ {
		in := randomReceipts(rand.New(rand.NewSource(seed)), 1+int(seed%receiptDebugTail), "w")
		out, k, d := retainEmbeddingReceipts(in)
		if d != 0 || k != len(in) || reflect.ValueOf(out).Pointer() != reflect.ValueOf(in).Pointer() {
			t.Fatalf("seed %d: %d receipts (<= %d) were not returned as the same map (kept %d dropped %d)", seed, len(in), receiptDebugTail, k, d)
		}
	}
}

// A model whose only winner is old must survive a flood of newer receipts of other models.
func TestRetainEmbeddingReceiptsKeepsOldWinnerOfQuietModel(t *testing.T) {
	in := map[string]semanticEmbeddingReceipt{}
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	in["old"] = semanticEmbeddingReceipt{Profile: seam.PalaceEmbeddingProfile{Model: "quiet:latest", InputScheme: "s", Dimensions: 8}, SavedAt: old.Format(time.RFC3339Nano)}
	for i := 0; i < 500; i++ {
		in[fmt.Sprintf("n%03d", i)] = semanticEmbeddingReceipt{
			Profile: seam.PalaceEmbeddingProfile{Model: "busy", InputScheme: "s", Dimensions: 4},
			SavedAt: old.Add(time.Duration(i+1) * time.Hour).Format(time.RFC3339Nano)}
	}
	out, k, d := retainEmbeddingReceipts(in)
	if _, ok := out["old"]; !ok || k != receiptDebugTail+1 || d != 500+1-k {
		t.Fatalf("kept=%d dropped=%d old kept=%v", k, d, ok)
	}
	if want, got := pinsOf([]map[string]semanticEmbeddingReceipt{in}, []string{"quiet", "busy"}), pinsOf([]map[string]semanticEmbeddingReceipt{out}, []string{"quiet", "busy"}); !reflect.DeepEqual(want, got) {
		t.Fatalf("pins changed: %v vs %v", want, got)
	}
}
