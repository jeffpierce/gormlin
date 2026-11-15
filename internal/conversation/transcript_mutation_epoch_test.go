package conversation

import (
	"context"
	"testing"
	"time"
)

func TestTranscriptMutationEpochOrdersWritesAndPlacement(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := files.AppendFact(ctx, "epoch-conversation", factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
		t.Fatal(err)
	}
	before, idle := transcriptEpochSnapshot(files)
	if !idle {
		t.Fatal("completed write remains active")
	}
	archive, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	if version, idle := transcriptEpochSnapshot(archive); !idle || version != before {
		t.Fatal("archive view does not share the active epoch")
	}
	quietActive := &TranscriptFiles{root: files.root, quiet: true}
	if version, idle := transcriptEpochSnapshot(quietActive); !idle || version != before {
		t.Fatal("quiet active view does not share its home's epoch")
	}
	unlock, valid := lockTranscriptEpoch(files, before)
	if !valid {
		t.Fatal("fresh epoch refused")
	}
	done := make(chan error, 1)
	go func() { done <- files.moveToArchive("epoch-conversation") }()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("placement crossed held epoch: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if release, valid := lockTranscriptEpoch(archive, before); valid {
		release()
		t.Fatal("stale epoch survived placement change")
	}
	current, idle := transcriptEpochSnapshot(files)
	if !idle || current == before {
		t.Fatal("completed placement was not recorded")
	}
	if err := archive.AppendFact(ctx, "epoch-conversation", factMeta, ConversationMeta{Title: "retained"}); err != nil {
		t.Fatal(err)
	}
	if release, valid := lockTranscriptEpoch(files, current); valid {
		release()
		t.Fatal("stale epoch survived an archived-view append")
	}
	current, idle = transcriptEpochSnapshot(files)
	if !idle {
		t.Fatal("archived-view append remains active")
	}
	finish := beginTranscriptMutation(archive)
	if _, idle := transcriptEpochSnapshot(files); idle {
		t.Fatal("in-flight mutation appeared idle")
	}
	if release, valid := lockTranscriptEpoch(files, current); valid {
		release()
		t.Fatal("in-flight mutation accepted stale token")
	}
	finish()
	finish() // completion is idempotent
	if _, idle := transcriptEpochSnapshot(files); !idle {
		t.Fatal("finished mutation remains active")
	}
}
