package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixedBootstrap seam.PalaceBootstrapResponse

func (f fixedBootstrap) Bootstrap(context.Context, seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	return seam.PalaceBootstrapResponse(f), nil
}

// loadBootstrapTurn reads the 12:46 snapshot's prime bootstrap and the twelve
// whiffs Jeff's 12:45 prompt drew (prime profile + gormlin_bugs), with every
// text value replaced by 'x' of the same byte length (testdata).
func loadBootstrapTurn(t *testing.T) (seam.PalaceBootstrapResponse, []palace.WhiffRenderedHit) {
	t.Helper()
	raw, err := os.ReadFile("testdata/bootstrap_turn_1246.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Bootstrap seam.PalaceBootstrapResponse
		Whiffs    []palace.WhiffRenderedHit
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Bootstrap.Handoff == nil || len(fixture.Whiffs) != 12 {
		t.Fatalf("fixture is not the 12-whiff bootstrap turn: handoff=%v whiffs=%d", fixture.Bootstrap.Handoff != nil, len(fixture.Whiffs))
	}
	return fixture.Bootstrap, fixture.Whiffs
}

func prepareBootstrapTurn(t *testing.T, boot seam.PalaceBootstrapResponse, hits []palace.WhiffRenderedHit) (contextEnvelope, []map[string]any) {
	t.Helper()
	var logs bytes.Buffer
	service := New(fixedBootstrap(boot), ScopedWhiffFunc(func(context.Context, WhiffRequest) (palace.WhiffPayload, error) {
		return palace.WhiffPayload{Hits: hits}, nil
	}), slog.New(slog.NewJSONHandler(&logs, nil)))
	prepared, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "bootstrap-turn", Database: "prime", Bootstrap: true, Prompt: "I like Option C. Let's do it."})
	if err != nil {
		t.Fatal(err)
	}
	var envelope contextEnvelope
	if err := json.Unmarshal([]byte(prepared.Text), &envelope); err != nil || len(prepared.Text) > maxContextJSONBytes {
		t.Fatalf("context malformed or over the bound (%d bytes): %v", len(prepared.Text), err)
	}
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) == nil {
			lines = append(lines, entry)
		}
	}
	return envelope, lines
}

func logLine(lines []map[string]any, msg string) map[string]any {
	for _, line := range lines {
		if line["msg"] == msg {
			return line
		}
	}
	return nil
}

// w2rank_review2 R1: on c25eb8ffe twelve whiffs pushed the handoff and every
// bootstrap stub out of a bootstrap turn while the log said bootstrap_read=true.
// Whiffs now go first, and every cut is named on the prepared line.
func TestBootstrapTurnKeepsHandoffAndStubsOverWhiffs(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	envelope, lines := prepareBootstrapTurn(t, boot, hits)
	if envelope.Bootstrap == nil || envelope.Bootstrap.Handoff == nil || envelope.Bootstrap.Handoff.ID != boot.Handoff.ID {
		t.Fatalf("the handoff lost to whiffs: %d whiffs sent, bootstrap=%+v", len(envelope.Whiffs), envelope.Bootstrap)
	}
	stubs := len(envelope.Bootstrap.Recent) + len(envelope.Bootstrap.Project) + len(envelope.Bootstrap.Sessions) +
		len(envelope.Bootstrap.About) + len(envelope.Bootstrap.Shared)
	all := len(boot.Recent) + len(boot.Project) + len(boot.Sessions) + len(boot.About) + len(boot.Shared)
	if len(envelope.Whiffs) > 0 && stubs < all {
		t.Fatalf("%d whiffs were kept while %d of %d bootstrap stubs were cut", len(envelope.Whiffs), all-stubs, all)
	}
	prepared := logLine(lines, "palace automatic context prepared")
	if prepared == nil || prepared["handoff_sent"] != true || prepared["level"] != "INFO" {
		t.Fatalf("prepared line missing or wrong: %v", prepared)
	}
	cuts, _ := prepared["envelope_cut"].(string)
	named := strings.Split(cuts, ",")
	if len(named) != len(hits)-len(envelope.Whiffs)+all-stubs || prepared["envelope_cut_cause"] != cutCause {
		t.Fatalf("prepared line does not name every cut: %v", prepared)
	}
	seenStub := false
	for _, cut := range named {
		isWhiff := strings.HasPrefix(cut, cutWhiff+":")
		if isWhiff && seenStub {
			t.Fatalf("a stub was cut before a whiff: %s", cuts)
		}
		seenStub = seenStub || !isWhiff
	}
	if logLine(lines, "palace automatic context cut the handoff") != nil {
		t.Fatalf("handoff cut reported although it was sent: %v", lines)
	}
}

// A handoff that cannot fit at all is the one cut that breaks the session's
// continuity: it is logged at ERROR by name.
func TestBootstrapTurnHandoffCutIsAnError(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	handoff := *boot.Handoff
	handoff.Content = strings.Repeat("x", maxContextJSONBytes)
	boot.Handoff = &handoff
	envelope, lines := prepareBootstrapTurn(t, boot, hits)
	if envelope.Bootstrap != nil && envelope.Bootstrap.Handoff != nil {
		t.Fatal("an over-bound handoff was sent")
	}
	line := logLine(lines, "palace automatic context cut the handoff")
	want := cutHandoff + ":" + boot.Scope.Handoff + ":"
	if line == nil || line["level"] != "ERROR" || !strings.HasPrefix(line["handoff_cut"].(string), want) {
		t.Fatalf("handoff cut not logged at ERROR by name: %v", line)
	}
	if prepared := logLine(lines, "palace automatic context prepared"); prepared == nil || prepared["handoff_sent"] != false {
		t.Fatalf("prepared line still claims the handoff: %v", prepared)
	}
}
