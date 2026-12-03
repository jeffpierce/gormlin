package message

// palace_rollover_marker_test.go — w2miss: when the rollover-evidence read
// fails, the 'unavailable' marker goes after the context inside the same
// bound. On 438aa4c41 a context already at the bound was dropped whole for it,
// with no line saying so. Now the context is cut the normal way (its
// lowest-priority whiff) to leave the marker room, and the cut is named.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacecontext"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRolloverMarkerCutsTheLowestRecordInsteadOfTheContext(t *testing.T) {
	hits := make([]palace.WhiffRenderedHit, 24)
	for i := range hits {
		hits[i] = palace.WhiffRenderedHit{Database: "prime", MemoryID: int64(i + 1), Subject: fmt.Sprintf("orchard note %d", i+1),
			Snippet: strings.Repeat("x", 900), Arm: palace.WhiffArmDense}
	}
	database := "prime"
	definition := &seam.StandingAgentDefinition{Standing: true, Database: &database}
	turn := func(fresh bool, readErr error) (string, []string, string) {
		var serviceLogs, messageLogs bytes.Buffer
		service := palacecontext.New(nil, palacecontext.ScopedWhiffFunc(func(context.Context, palacecontext.WhiffRequest) (palacecontext.WhiffResult, error) {
			return palacecontext.WhiffResult{WhiffPayload: palace.WhiffPayload{Hits: hits}}, nil
		}), slog.New(slog.NewJSONHandler(&serviceLogs, nil)))
		store := &unavailableBootstrapStore{keyframeContextStore: &keyframeContextStore{}, err: readErr}
		a := &Authority{store: store, palaceTurnContext: service}
		cmd := promptCommand("what is the orchard pump schedule")
		cmd.ConversationID = "rollover-marker"
		text := a.automaticPalaceText(context.Background(), slog.New(slog.NewJSONHandler(&messageLogs, nil)),
			palaceTurn{fresh: fresh, cmd: cmd, definition: definition, whiffIncomplete: func() {}}, false)
		var envelope struct {
			Whiffs []struct {
				Database string
				MemoryID int64
			} `json:"whiffs"`
		}
		var sent []string
		if first, _, _ := strings.Cut(text, "\n"); json.Unmarshal([]byte(first), &envelope) == nil {
			for _, whiff := range envelope.Whiffs {
				sent = append(sent, fmt.Sprintf("%s:%d", whiff.Database, whiff.MemoryID))
			}
		}
		return text, sent, serviceLogs.String() + messageLogs.String()
	}
	// Pad the first whiff until the context sits exactly at the 16 KiB bound.
	text, _, _ := turn(false, nil)
	hits[0].Snippet += strings.Repeat("x", seam.PalaceTurnContextMaxBytes-len(text))
	text, want, _ := turn(false, nil)
	if len(text) != seam.PalaceTurnContextMaxBytes || len(want) < 2 {
		t.Fatalf("could not put the context at the bound: %d bytes, %d whiffs", len(text), len(want))
	}

	text, sent, logs := turn(true, errors.New("rollover evidence unreadable"))
	t.Logf("at the bound: %d whiffs; with the read failed: %d bytes, %d whiffs sent", len(want), len(text), len(sent))
	if len(text) > seam.PalaceTurnContextMaxBytes || !strings.HasSuffix(text, `"bootstrap_cause":"rollover_evidence_unavailable"}`) {
		t.Fatalf("marker missing or the bound broken: %d bytes, tail %q", len(text), text[max(0, len(text)-120):])
	}
	if len(sent) == 0 || !slices.Equal(sent, want[:len(sent)]) || len(sent) >= len(want) {
		t.Fatalf("the context was not kept minus its lowest records: sent %v, at the bound %v", sent, want)
	}
	for _, cut := range want[len(sent):] {
		if !strings.Contains(logs, `"envelope_cut":"whiff:`+cut) && !strings.Contains(logs, `,whiff:`+cut) {
			t.Fatalf("cut whiff %s not named in envelope_cut: %s", cut, logs)
		}
	}
	if strings.Contains(logs, `"level":"ERROR"`) {
		t.Fatalf("an ERROR was logged although the context was kept: %s", logs)
	}
}

// A context service that leaves no room for the marker breaks the turn's
// continuity when its context is dropped: that is an ERROR with its cause.
func TestRolloverMarkerOverTheBoundIsAnError(t *testing.T) {
	var logs bytes.Buffer
	store := &unavailableBootstrapStore{keyframeContextStore: &keyframeContextStore{}, err: errors.New("unreadable")}
	a := &Authority{store: store, palaceTurnContext: palaceTurnContextFunc(func(context.Context, seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
		return seam.PalaceTurnContext{Text: `{"x":"` + strings.Repeat("x", seam.PalaceTurnContextMaxBytes-8) + `"}`}, nil
	})}
	text := a.automaticPalaceText(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
		palaceTurn{fresh: true, cmd: seam.SendCommand{ConversationID: "over"}, whiffIncomplete: func() {}}, false)
	if !strings.Contains(text, "rollover_evidence_unavailable") || !strings.Contains(logs.String(), `"level":"ERROR"`) ||
		!strings.Contains(logs.String(), `"cause_type":"rollover_marker_over_limit"`) {
		t.Fatalf("dropped context not logged at ERROR with its cause: text=%d bytes logs=%s", len(text), logs.String())
	}
}
