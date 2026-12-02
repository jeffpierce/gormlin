package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strconv"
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
	service := New(fixedBootstrap(boot), ScopedWhiffFunc(func(context.Context, WhiffRequest) (WhiffResult, error) {
		return WhiffResult{WhiffPayload: palace.WhiffPayload{Hits: hits}}, nil
	}), slog.New(slog.NewJSONHandler(&logs, nil)))
	prepared, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "bootstrap-turn", Database: "prime", Bootstrap: true, Prompt: "I like Option C. Let's do it."})
	if err != nil {
		t.Fatal(err)
	}
	var envelope contextEnvelope
	if err := json.Unmarshal([]byte(prepared.Text), &envelope); err != nil || len(prepared.Text) > seam.PalaceTurnContextBootstrapMaxBytes {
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
	// A stub may stay out while a whiff is sent only if the stub could not
	// fit even with every whiff gone: the whiff took room the stub never had.
	missing := missingStubs(boot, envelope)
	for _, cut := range missing {
		if len(envelope.Whiffs) > 0 && fitsWithoutWhiffs(t, envelope, cut) {
			t.Fatalf("stub %s:%d lost to %d whiffs", cut.arm, cut.stub.ID, len(envelope.Whiffs))
		}
	}
	prepared := logLine(lines, "palace automatic context prepared")
	if prepared == nil || prepared["handoff_sent"] != true || prepared["level"] != "INFO" {
		t.Fatalf("prepared line missing or wrong: %v", prepared)
	}
	cuts, _ := prepared["envelope_cut"].(string)
	named := strings.Split(cuts, ",")
	if cuts == "" {
		named = nil
	}
	t.Logf("context_bytes=%v whiffs_sent=%d envelope_cut=%s stubs_deduped=%v", prepared["context_bytes"], len(envelope.Whiffs), cuts, prepared["stubs_deduped"])
	if len(named) != len(hits)-len(envelope.Whiffs)+len(missing) || (len(named) > 0 && prepared["envelope_cut_cause"] != cutCauseFor(seam.PalaceTurnContextBootstrapMaxBytes)) {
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
	handoff.Content = strings.Repeat("x", seam.PalaceTurnContextBootstrapMaxBytes)
	boot.Handoff = &handoff
	envelope, lines := prepareBootstrapTurn(t, boot, hits)
	if envelope.Bootstrap == nil || envelope.Bootstrap.Handoff != nil {
		t.Fatal("an over-bound handoff was sent")
	}
	line := logLine(lines, "palace automatic context cut the handoff")
	want := cutHandoff + ":" + boot.Scope.Handoff + ":"
	if line == nil || line["level"] != "ERROR" || !strings.HasPrefix(line["handoff_cut"].(string), want) {
		t.Fatalf("handoff cut not logged at ERROR by name: %v", line)
	}
	// The model is told which handoff it did not get (w2fix review a2).
	for _, role := range envelope.Bootstrap.Roles {
		if role.Role == "handoff" && (role.Available || !strings.Contains(role.Notice, want+strconv.FormatInt(boot.Handoff.ID, 10))) {
			t.Fatalf("handoff role does not name the cut handoff: %+v", role)
		}
	}
	if prepared := logLine(lines, "palace automatic context prepared"); prepared == nil || prepared["handoff_sent"] != false {
		t.Fatalf("prepared line still claims the handoff: %v", prepared)
	}
}
