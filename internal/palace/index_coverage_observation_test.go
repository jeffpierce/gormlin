package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type failingCoverageSource struct {
	*fakeIndexCoverageSource
	catalogErr error
	viewErr    error
}

func (s *failingCoverageSource) DatabaseNames(ctx context.Context) ([]string, error) {
	if s.catalogErr != nil {
		return nil, s.catalogErr
	}
	return s.fakeIndexCoverageSource.DatabaseNames(ctx)
}

func (s *failingCoverageSource) AcquireView(ctx context.Context, database string) (View, error) {
	if s.viewErr != nil {
		return nil, s.viewErr
	}
	return s.fakeIndexCoverageSource.AcquireView(ctx, database)
}

func TestCoverageRepinReportsStaleWithoutMutatingOldPin(t *testing.T) {
	ctx := context.Background()
	cov := NewIndexCoverage(nil)
	old := pinnedFixtureCohort
	newPin := VectorCohort{Model: "next", InputScheme: "subject+content-v2", ModelDigest: "next-digest", Dimensions: 4}
	source := &fakeIndexCoverageSource{names: []string{"fixture"}, snap: indexCoverageFixture(),
		gen: Generation{Database: "fixture", Sequence: 4, Digest: "d4"}}
	cov.SetPinnedCohort(old, 3)
	req := seam.PalaceIndexCoverageQuery{Database: "fixture", Freshness: "current"}
	if _, err := cov.ReadPinned(ctx, source, req, old, 3); err != nil {
		t.Fatal(err)
	}
	cov.SetPinnedCohort(newPin, 4)
	gen, state, built := cov.Stamp("fixture")
	if state != ProjectionStale || gen != source.gen || built != (BuiltUnder{Cohort: old, ConfigRevision: 3}) {
		t.Fatalf("repinned stamp = %+v %v %+v", gen, state, built)
	}
	if fp := cov.Footprint("fixture"); fp.State != ProjectionStale || fp.Entries == 0 {
		t.Fatalf("repinned footprint = %+v", fp)
	}
	req.Freshness = "stamped"
	oldReply, err := cov.ReadPinned(ctx, source, req, old, 3)
	if err != nil || oldReply.State != string(ProjectionReady) || oldReply.ConfigRevision != 3 {
		t.Fatalf("request-owned old pin = %+v, %v", oldReply, err)
	}
	newReply, err := cov.ReadPinned(ctx, source, req, newPin, 4)
	if err != nil || newReply.State != string(ProjectionStale) {
		t.Fatalf("new pin stamped read = %+v, %v", newReply, err)
	}
	cov.SetPinnedCohort(old, 3) // an older request must not roll back the live pin
	if _, state, _ := cov.Stamp("fixture"); state != ProjectionStale {
		t.Fatalf("older pin made stale state %v", state)
	}
	req.Freshness = "current"
	if _, err := cov.ReadPinned(ctx, source, req, newPin, 4); err != nil {
		t.Fatal(err)
	}
	if _, state, built := cov.Stamp("fixture"); state != ProjectionReady || built.ConfigRevision != 4 || built.Cohort != newPin {
		t.Fatalf("rebuilt stamp = %v %+v", state, built)
	}
}

func TestCoverageReadRefusalsAreCorrelatedAndRedacted(t *testing.T) {
	var logs bytes.Buffer
	cov := NewIndexCoverage(slog.New(slog.NewJSONHandler(&logs, nil)))
	base := &fakeIndexCoverageSource{names: []string{"fixture"}, snap: indexCoverageFixture(),
		gen: Generation{Database: "fixture", Sequence: 2, Digest: "d2"}}
	secret := "private dependency body must not appear"
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name, cause string
		call        func() error
	}{
		{"invalid", "invalid_request", func() error {
			_, err := cov.Read(context.Background(), base, seam.PalaceIndexCoverageQuery{Database: "fixture", SampleLimit: 101})
			return err
		}},
		{"missing", CauseProjectionUnavailable, func() error {
			_, err := cov.Read(context.Background(), base, seam.PalaceIndexCoverageQuery{Database: "missing"})
			return err
		}},
		{"catalog", CauseProjectionUnavailable, func() error {
			_, err := cov.Read(context.Background(), &failingCoverageSource{fakeIndexCoverageSource: base, catalogErr: errors.New(secret)}, seam.PalaceIndexCoverageQuery{Database: "fixture"})
			return err
		}},
		{"view", CauseProjectionUnavailable, func() error {
			_, err := cov.Read(context.Background(), &failingCoverageSource{fakeIndexCoverageSource: base, viewErr: errors.New(secret)}, seam.PalaceIndexCoverageQuery{Database: "fixture", Freshness: "current"})
			return err
		}},
		{"cancelled", "cancelled", func() error {
			_, err := cov.Read(cancelled, base, seam.PalaceIndexCoverageQuery{Database: "fixture"})
			return err
		}},
		{"scoped", "invalid_request", func() error {
			_, err := cov.ReadScoped(context.Background(), nil, VectorCohort{}, 0, seam.PalaceArchiveAll, nil)
			return err
		}},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			if err := tc.call(); err == nil {
				t.Fatal("expected refusal")
			}
			if strings.Contains(logs.String(), secret) {
				t.Fatal("dependency body leaked to diagnostics")
			}
			var entry map[string]any
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var candidate map[string]any
				if err := json.Unmarshal([]byte(line), &candidate); err != nil {
					t.Fatalf("bad diagnostic JSON %q: %v", line, err)
				}
				if candidate["operation"] == "projection_read" {
					entry = candidate
				}
			}
			if entry == nil || entry["cause"] != tc.cause || entry["op"] == "" {
				t.Fatalf("missing refusal diagnostic: %s", logs.String())
			}
			op, ok := entry["op"].(string)
			if !ok || seen[op] {
				t.Fatalf("operation identity missing or reused: %+v", entry)
			}
			seen[op] = true
		})
	}
}

func TestCoverageDiagnosticIdentifiers(t *testing.T) {
	if got := coverageLogIdentifier("memory 日本"); got != "memory 日本" {
		t.Fatalf("printable catalog identity lost: %q", got)
	}
	for _, value := range []string{"line\nbreak", strings.Repeat("x", 257), "\xff"} {
		if got := coverageLogIdentifier(value); got != "[invalid]" {
			t.Fatalf("unsafe or oversized identity = %q", got)
		}
	}
}
