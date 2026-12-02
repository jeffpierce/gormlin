package palacecontext

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var listedUnder = regexp.MustCompile(`entries ([0-9, ]+) of (\S+) are listed under (\w+)`)

// w2fix review a2 D3: a deduped stub was kept under project, which is cut
// before shared, so with a handoff of ~8 KB or more it reached the model
// nowhere while shared's notice said it was listed under project. The sizes
// are the JSON-escaped bodies of prime_handoff:79, :80 and :22 in the 12:46
// snapshot (the reviewer's three rows), then a sweep up to the bound. On
// every size: (a) every "listed under" claim is true of the envelope sent;
// (b) a gormlin:300-302 stub that is not sent could not have fit.
func TestDedupedStubsNeverPointNowhere(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	sizes := []int{8012, 8961, 12317}
	for size := 6000; size <= 27000; size += 250 {
		sizes = append(sizes, size)
	}
	for i, size := range sizes {
		handoff := *boot.Handoff
		handoff.Content = strings.Repeat("x", size)
		trial := boot
		trial.Handoff = &handoff
		envelope, _ := prepareBootstrapTurn(t, trial, hits)
		if envelope.Bootstrap == nil {
			t.Fatalf("handoff %d B: no bootstrap sent", size)
		}
		for _, role := range envelope.Bootstrap.Roles {
			for _, claim := range listedUnder.FindAllStringSubmatch(role.Notice, -1) {
				rows, database := testStubArm(envelope.Bootstrap, claim[3])
				for _, id := range strings.Split(claim[1], ", ") {
					n, _ := strconv.ParseInt(id, 10, 64)
					if database != claim[2] || !slices.ContainsFunc(*rows, func(s seam.PalaceBootstrapStub) bool { return s.ID == n }) {
						t.Fatalf("handoff %d B: %s says %s:%s is listed under %s, which sent %+v", size, role.Role, claim[2], id, claim[3], *rows)
					}
				}
			}
		}
		for _, cut := range missingStubs(trial, envelope) {
			if cut.stub.ID >= 300 && cut.stub.ID <= 302 && fitsWith(t, envelope, func(e *contextEnvelope) {
				e.Bootstrap.Shared = append(e.Bootstrap.Shared, cut.stub)
			}) {
				t.Fatalf("handoff %d B: gormlin:%d fits under shared but reached the model nowhere", size, cut.stub.ID)
			}
		}
		if i < 3 {
			t.Logf("handoff %d B: project=%v shared=%v whiffs=%d", size, stubIDs(envelope.Bootstrap.Project), stubIDs(envelope.Bootstrap.Shared), len(envelope.Whiffs))
		}
	}
}

func stubIDs(rows []seam.PalaceBootstrapStub) []int64 {
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.ID)
	}
	return out
}

// jeff:218 (option C, both): a session's first turn carried ~23 KB of
// orientation inside a 16 KiB bound, so it sent no whiff. Stubs now go
// without written_by and the first turn is bounded at 26 KiB: the real
// fixture's turn sends the handoff, every stub and all twelve whiffs.
func TestFirstTurnSendsWhiffsWithoutStubProvenance(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	envelope, lines := prepareBootstrapTurn(t, boot, hits)
	if envelope.Bootstrap == nil || envelope.Bootstrap.Handoff == nil || len(missingStubs(boot, envelope)) != 0 || len(envelope.Whiffs) != len(hits) {
		t.Fatalf("first turn sent %d of %d whiffs, %d stubs missing", len(envelope.Whiffs), len(hits), len(missingStubs(boot, envelope)))
	}
	if previous := envelope.Bootstrap.PreviousHandoff; previous == nil || previous.WrittenBy != nil {
		t.Fatalf("previous handoff stub missing or still carries written_by: %+v", previous)
	}
	for _, arm := range []string{"recent", "sessions", "project", "shared", "about"} {
		rows, _ := testStubArm(envelope.Bootstrap, arm)
		for _, stub := range *rows {
			if stub.WrittenBy != nil {
				t.Fatalf("%s:%d still carries written_by", arm, stub.ID)
			}
		}
	}
	prepared := logLine(lines, "palace automatic context prepared")
	if prepared == nil || prepared["context_limit_bytes"] != float64(seam.PalaceTurnContextBootstrapMaxBytes) || prepared["stub_written_by_dropped"] == float64(0) {
		t.Fatalf("prepared line: %v", prepared)
	}
	t.Logf("first turn: %v bytes, %d whiffs, written_by dropped from %v stubs", prepared["context_bytes"], len(envelope.Whiffs), prepared["stub_written_by_dropped"])
}

// Any later turn stays inside 16 KiB however much the whiff brings.
func TestLaterTurnStaysInside16KiB(t *testing.T) {
	_, hits := loadBootstrapTurn(t)
	many := append(append(cloneHits(hits), cloneHits(hits)...), cloneHits(hits)...)
	for i := range many {
		many[i].MemoryID += int64(1000 * (i / len(hits)))
		many[i].Snippet = strings.Repeat("x", 900)
	}
	var logs bytes.Buffer
	service := New(fixedBootstrap{}, ScopedWhiffFunc(func(context.Context, WhiffRequest) (WhiffResult, error) {
		return WhiffResult{WhiffPayload: palace.WhiffPayload{Hits: many}}, nil
	}), slog.New(slog.NewJSONHandler(&logs, nil)))
	prepared, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "later-turn", Database: "prime", Prompt: "what did we decide about option C?"})
	if err != nil || prepared.Text == "" || len(prepared.Text) > seam.PalaceTurnContextMaxBytes || prepared.WhiffCount == len(many) {
		t.Fatalf("later turn: %d bytes, %d of %d whiffs, err %v", len(prepared.Text), prepared.WhiffCount, len(many), err)
	}
	if !strings.Contains(logs.String(), `"envelope_cut_cause":"context_json_over_16KiB"`) {
		t.Fatalf("later turn's cut not named against 16 KiB: %s", logs.String())
	}
}

// w2fix review a2: a context-meter estimate recorded whiff habituation, so
// the next real turn on the same topic went from 7 whiffs to 1. An estimate
// sends nothing and must not hold anything back.
func TestEstimateDoesNotHabituate(t *testing.T) {
	_, hits := loadBootstrapTurn(t)
	service := New(fixedBootstrap{}, ScopedWhiffFunc(func(_ context.Context, req WhiffRequest) (WhiffResult, error) {
		var shown []palace.WhiffRenderedHit
		for _, hit := range hits {
			if req.Skip == nil || !req.Skip(hit.Database, hit.MemoryID) {
				shown = append(shown, hit)
			}
		}
		return WhiffResult{WhiffPayload: palace.WhiffPayload{Hits: shown}}, nil
	}), slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	req := seam.PalaceTurnContextRequest{ConversationID: "meter", Database: "prime", Prompt: "what did we decide about the option C whiff budget?"}
	estimate := req
	estimate.Estimate = true
	if _, err := service.PreparePalaceTurnContext(context.Background(), estimate); err != nil {
		t.Fatal(err)
	}
	turn, err := service.PreparePalaceTurnContext(context.Background(), req)
	if err != nil || turn.WhiffCount != len(hits) {
		t.Fatalf("real turn after an estimate sent %d of %d whiffs (err %v)", turn.WhiffCount, len(hits), err)
	}
	again, _ := service.PreparePalaceTurnContext(context.Background(), req)
	if again.WhiffCount != 0 {
		t.Fatalf("a real turn no longer habituates: the repeat sent %d whiffs", again.WhiffCount)
	}
}
