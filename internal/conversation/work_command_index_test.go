package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restartWorkCommandIndex drops this process's index of the store's
// transcripts, as a restart does; the next lookup rebuilds it from disk.
func restartWorkCommandIndex(t *testing.T, s *Store) {
	t.Helper()
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	workCommandIndexes.Delete(summaryBookKey(files.root))
}

func forgetWorkBooks(dispatch *WorkDispatch, operation seam.OpaqueID) {
	work.mu.Lock()
	delete(work.invocations, dispatch.command.WorkOriginID)
	delete(work.freshOrigins, dispatch.command.WorkOriginID)
	delete(work.plans, dispatch.command.WorkOriginID)
	delete(work.planCommands, dispatch.command.CommandID)
	work.mu.Unlock()
	journal.mu.Lock()
	delete(journal.intents, string(operation))
	journal.mu.Unlock()
}

// A work command that was sent is answered with its original acceptance, not
// sent again: from the index kept by the write, from the index rebuilt from
// the transcript after a restart, and with the transcript archived and
// compressed. A fresh command is admitted without reading any transcript.
func TestWorkCommandIndexRefusesSentCommandLiveRestartedAndArchived(t *testing.T) {
	ctx := context.Background()
	s, producer, dispatch, send, accepted := workStopFixture(t)
	opens := workReplayOpens.Load()
	if _, err := dispatch.BeginWorkDispatch(ctx, send, accepted); err != nil {
		t.Fatal(err)
	}
	if read := workReplayOpens.Load() - opens; read != 0 {
		t.Fatalf("admitting a fresh command read %d transcripts", read)
	}
	replayed := func(step string) {
		t.Helper()
		forgetWorkBooks(dispatch, accepted.OperationID)
		reopened, err := s.NewWorkDispatch(producer, seam.SurfaceEndpoint{EndpointID: "new-endpoint"}, dispatch.command)
		if err != nil {
			t.Fatal(err)
		}
		_, replay, err := reopened.Prepare(ctx)
		if err != nil || replay == nil || replay.OperationID != accepted.OperationID || replay.ReceiptID != accepted.ReceiptID {
			t.Fatalf("%s: the sent command was not answered with its acceptance: %+v %v", step, replay, err)
		}
	}
	replayed("live index")
	restartWorkCommandIndex(t, s)
	replayed("index rebuilt after a restart")
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	child := string(dispatch.command.Target.ConversationID)
	if err = files.moveToArchive(child); err != nil {
		t.Fatal(err)
	}
	restartWorkCommandIndex(t, s)
	found, err := s.scanRetainedWorkCommand(ctx, dispatch.command.CommandID)
	if err != nil || !found.Found || found.Admission == nil || found.ConversationID != dispatch.command.Target.ConversationID {
		t.Fatalf("archived and compressed: the sent command was not found: %+v %v", found, err)
	}
	if _, err = files.removeTranscript(child); err != nil {
		t.Fatal(err)
	}
	if found, err = s.scanRetainedWorkCommand(ctx, dispatch.command.CommandID); err != nil || found.Found {
		t.Fatalf("a deleted transcript is still evidence: %+v %v", found, err)
	}
}

// The boot pass finds admission and decision ids on lines longer than its
// buffer and result operation ids from a line's head, skips other lines
// unread, and reports a torn line as an error so the transcript is read
// directly instead.
func TestScanWorkCommandLines(t *testing.T) {
	big := strings.Repeat("x", 600<<10)
	body := `{"version":1,"entry_id":"a","kind":"message","message":{"content":"` + big + `"}}` + "\n" +
		`{"version":1,"entry_id":"b","kind":"admission","accepted":{"pad":"` + big + `","command_id":"cmd-a"}}` + "\n" +
		`{"version":1,"entry_id":"c","kind":"fact","fact":"head","value":{"decision":{"command":{"command_id":"not-a-decision"}}}}` + "\n" +
		`{"version":1,"entry_id":"d","kind":"fact","fact":"` + workDecisionFact + `","value":{"decision":{"command":{"command_id":"cmd-d"}}}}` + "\n\n" +
		`{"version":1,"entry_id":"e","kind":"result","conversation_id":"c","operation_id":"op-e","at":"2026-11-24T00:00:00Z","result":{"outcome":"completed","pad":"` + big + `"}}` + "\n" +
		`{"version":1,"entry_id":"f","kind":"result","operation_id":"op\u0026f","at":"2026-11-24T00:00:00Z","result":{}}` + "\n" +
		`{"version":1,"entry_id":"g","kind":"result","at":"2026-11-24T00:00:00Z","result":{"operation_id":"nested"}}` + "\n"
	var got []indexKey
	read, err := scanWorkCommandLines(strings.NewReader(body), func(key indexKey) { got = append(got, key) })
	want := []indexKey{{id: "cmd-a"}, {id: "cmd-d"}, {operation: true, id: "op-e"}, {operation: true, id: "op&f"}}
	if err != nil || read != int64(len(body)) || len(got) != len(want) {
		t.Fatalf("ids %v read %d of %d err %v", got, read, len(body), err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids %v, want %v", got, want)
		}
	}
	if _, err = scanWorkCommandLines(strings.NewReader(`{"version":1,"entry_id":"e","kind":"admission"`), func(indexKey) {}); err == nil {
		t.Fatal("a torn admission line was indexed as clean")
	}
}

// An operation's outcome after a restart is read from the one transcript
// that holds its result line; no other conversation is parsed and kept open.
func TestFindOperationOutcomeParsesOnlyTheNamedTranscript(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		conv, op := fmt.Sprintf("conv-%d", i), fmt.Sprintf("op-%d", i)
		if err = files.AppendFact(ctx, conv, factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
			t.Fatal(err)
		}
		accepted, _ := json.Marshal(seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.OpaqueID(op)}, CommandID: seam.OpaqueID("cmd-" + op)})
		if _, err = files.AppendAdmission(ctx, conv, op, 0, accepted, seam.AcceptedOrigin{Kind: "chat"}); err != nil {
			t.Fatal(err)
		}
		if _, err = files.AppendResult(ctx, conv, op, 0, json.RawMessage(`{"outcome":"failed"}`), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	workCommandIndexes.Delete(summaryBookKey(root))
	reopened, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	outcome, _, found, err := reopened.FindOperationOutcome(ctx, "op-3")
	if err != nil || !found || outcome != "failed" {
		t.Fatalf("outcome %q found %v err %v", outcome, found, err)
	}
	if open := reopened.openIDs(); len(open) != 1 || open["conv-3"] == nil {
		t.Fatalf("parsed and kept open %d transcripts, want only conv-3", len(open))
	}
	if _, _, found, err = reopened.FindOperationOutcome(ctx, "op-unknown"); err != nil || found || len(reopened.openIDs()) != 1 {
		t.Fatalf("an unknown operation: found %v err %v open %d", found, err, len(reopened.openIDs()))
	}
}
