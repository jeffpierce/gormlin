package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// ---- the append check ----

func TestAppendCheckRefusesWithoutChangingTheFold(t *testing.T) {
	ctx := context.Background()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "append-check"
	lockTestConversation(t, files, id)
	// A result that names generation 1 with no bodies is refused, and the
	// refusal leaves the conversation as it was.
	payload, _ := json.Marshal(map[string]any{"conversation_id": id, "operation_id": "op-x", "conversation_head_id": "h1", "conversation_generation": 1, "message_id": "u"})
	_, err = files.AppendResult(ctx, id, "op-x", 1, payload, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "advances to generation 1 without its exact message pair") {
		t.Fatalf("append of an uncommittable result: %v", err)
	}
	unlock := files.lockConv(id, "test")
	state := files.openState(id)
	foldOK := state.committed != nil && state.committed.err == nil && state.committed.seen == len(state.ordered) && len(state.committed.p.heads) == 1
	unlock()
	if !foldOK {
		t.Fatalf("fold after the refused append is not the fold of the %d lines", len(state.ordered))
	}
	var head Head
	if found, err := files.ReadFact(ctx, id, factHead, &head); err != nil || !found || head.Generation != 0 {
		t.Fatalf("head after the refused append: %v %v %+v", found, err, head)
	}
	// A later, valid turn is still accepted and committed.
	b := &corpusBuilder{id: id}
	b.body("user", 1, "op-1", "u-1", false)
	b.body("assistant", 1, "op-1", "a-1", false)
	for _, l := range b.lines {
		if _, err := files.appendLine(id, l); err != nil {
			t.Fatal(err)
		}
	}
	good, _ := json.Marshal(map[string]any{"conversation_id": id, "operation_id": "op-1", "conversation_head_id": "h1", "conversation_generation": 1, "message_id": "u-1"})
	if _, err := files.AppendResult(ctx, id, "op-1", 1, good, nil, nil); err != nil {
		t.Fatalf("append of a committable result after a refusal: %v", err)
	}
	if found, err := files.ReadFact(ctx, id, factHead, &head); err != nil || !found || head.Generation != 1 || head.HeadID != "h1" {
		t.Fatalf("head after the valid append: %v %v %+v", found, err, head)
	}
	// The saved file reads back to the same projection as the live fold.
	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadTranscriptFile(path, id, mustTranscriptID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	want, wantErr := referenceProjectCommitted(id, reloaded.ordered)
	unlock = files.lockConv(id, "test")
	live := files.openState(id).committedOf(id)
	unlock()
	if wantErr != nil || live.err != nil || sameProjection(want, live.p) != "" {
		t.Fatalf("live fold and reloaded file disagree: %v %v %s", wantErr, live.err, sameProjection(want, live.p))
	}
}

func mustTranscriptID(t *testing.T, id string) string {
	t.Helper()
	transcriptID, err := TranscriptID(id)
	if err != nil {
		t.Fatal(err)
	}
	return transcriptID
}
