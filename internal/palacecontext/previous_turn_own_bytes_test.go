package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// previousTurnKeys are the envelope keys the previous-turn query owns.
var previousTurnKeys = []string{"previous_turn_whiffs", "previous_turn_whiff_status", "previous_turn_whiff_cause"}

// w2ctx2 review a3: a prompt under minPromptBytes ('k', '2', 'B.') runs no own
// query, so NewStoreWhiff let the previous turn's observation stand in, with
// its Truncated and TruncatedCount; runTurnWhiff wrote them into the own
// whiffs_truncated and omitted_count (16-26), and the previous query's status
// and cause into the own whiff_status and whiff_cause. At the 26 KiB bound
// that cost a bootstrap stub (rev3h: handoff 22 + pad 5388, prompt 'k': 17
// stubs with a previous turn, 18 without, recent:prime:619 cut for 0 hits).
// Through the real service, the own envelope with the previous-turn keys
// taken out must equal the run with no previous turn, byte for byte, at every
// pad, short prompt or not, degraded previous query or not.
func TestPreviousTurnQueryNeverChangesTheOwnEnvelopeBytes(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	// leaky answers as NewStoreWhiff did on b9b73c69c: with no own prompt the
	// previous query's truncation stood in for the own payload's.
	leaky := func(degraded string) ScopedWhiff {
		return ScopedWhiffFunc(func(_ context.Context, req WhiffRequest) (WhiffResult, error) {
			var result WhiffResult
			if req.Prompt != "" {
				result.Hits = cloneHits(hits[:7])
			} else {
				result.Truncated, result.TruncatedCount = true, 26
			}
			if req.ContextQuery != "" {
				result.PreviousTurnHits = cloneHits(hits[7:10])
				result.PreviousTurnDegradedCause = degraded
			}
			return result, nil
		})
	}
	run := func(b seam.PalaceBootstrapResponse, prompt, degraded string, previous seam.PalacePreviousTurn) (string, map[string]any) {
		var logs bytes.Buffer
		service := New(fixedBootstrap(b), leaky(degraded), slog.New(slog.NewJSONHandler(&logs, nil)))
		out, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			ConversationID: "own-bytes", Database: "prime", Bootstrap: true, Prompt: prompt, Previous: previous})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Text) > seam.PalaceTurnContextBootstrapMaxBytes {
			t.Fatalf("%q: %d B over the bound", prompt, len(out.Text))
		}
		return out.Text, logLine(logRecords(t, &logs), "palace automatic context prepared")
	}
	pads := []int{5388, 5394, 5400}
	for pad := 0; pad < 14000; pad += 211 {
		pads = append(pads, pad)
	}
	told, cut := false, false
	for _, prompt := range []string{"k", "2", "B.", "I like Option C."} {
		for _, degraded := range []string{"", "segmentation_degraded"} {
			for _, pad := range pads {
				b := boot
				handoff := *boot.Handoff
				handoff.Content += strings.Repeat("x", pad)
				b.Handoff = &handoff
				alone, _ := run(b, prompt, degraded, seam.PalacePreviousTurn{})
				beside, prepared := run(b, prompt, degraded, restartTurn)
				own, with := envelopeKeys(t, alone), envelopeKeys(t, beside)
				for _, key := range previousTurnKeys {
					delete(with, key)
				}
				if !maps.EqualFunc(own, with, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
					t.Fatalf("%q degraded=%q pad %d: the previous-turn query changed the own envelope\nalone:  %s\nbeside: %s\nprepared: %v",
						prompt, degraded, pad, ownFields(own), ownFields(with), prepared)
				}
				if degraded == "" {
					continue
				}
				cuts, _ := prepared["envelope_cut"].(string)
				switch {
				case strings.Contains(beside, `"previous_turn_whiff_cause":"`+degraded+`"`):
					told = true
				case strings.Contains(cuts, cutPreviousTurnStatus+":degraded"):
					cut = true // no room left: named, and no own record moved
				default:
					t.Fatalf("%q pad %d: the previous-turn degradation was left out without being named (cuts %q)", prompt, pad, cuts)
				}
			}
		}
	}
	if !told || !cut {
		t.Fatalf("the sweep must both tell the model the previous-turn query degraded (%v) and cut that for room (%v)", told, cut)
	}
}

// The degraded-turn WARN names the previous-turn whiffs cut over their byte
// budget, as the INFO prepared line does (Prime, w2ctx2 a4).
func TestDegradedLineNamesPreviousTurnCuts(t *testing.T) {
	_, hits := loadBootstrapTurn(t)
	long := cloneHits(hits[7:10])
	for i := range long {
		long[i].Snippet = strings.Repeat("y", 1500)
	}
	var logs bytes.Buffer
	service := New(nil, ScopedWhiffFunc(func(context.Context, WhiffRequest) (WhiffResult, error) {
		return WhiffResult{PreviousTurnHits: long}, WhiffDegraded("recall_degraded")
	}), slog.New(slog.NewJSONHandler(&logs, nil)))
	// The own whiff degraded, so the turn reports a partial failure.
	_, _ = service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "warn-cuts", Database: "prime", Prompt: "I like Option C.", Previous: restartTurn})
	line := logLine(logRecords(t, &logs), "palace automatic context degraded")
	if cuts, _ := line["previous_turn_whiffs_cut"].(string); line == nil || !strings.Contains(cuts, cutPreviousTurnWhiff+":") {
		t.Fatalf("degraded line lacks previous_turn_whiffs_cut: %v", line)
	}
}

func envelopeKeys(t *testing.T, text string) map[string]json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("envelope malformed: %v", err)
	}
	return out
}

// ownFields is the envelope minus the bootstrap body, for a readable failure.
func ownFields(keys map[string]json.RawMessage) string {
	var parts []string
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		value := keys[key]
		if key == "bootstrap" {
			var boot seam.PalaceBootstrapResponse
			_ = json.Unmarshal(value, &boot)
			parts = append(parts, "stubs="+itoa(len(boot.Recent)+len(boot.Sessions)+len(boot.Project)+len(boot.Shared)+len(boot.About)))
			continue
		}
		if key == "whiffs" || key == "previous_turn_whiffs" {
			var hits []palace.WhiffRenderedHit
			_ = json.Unmarshal(value, &hits)
			parts = append(parts, key+"="+itoa(len(hits)))
			continue
		}
		parts = append(parts, key+"="+string(value))
	}
	return strings.Join(parts, " ")
}

func itoa(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}
