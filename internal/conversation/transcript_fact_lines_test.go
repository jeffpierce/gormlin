package conversation

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Witnessed 2026-10-27 17:32 on a copy of the project lead's r99 profile: 36 transcripts
// written before fact lines existed were not listed ("transcript has no owner
// fact"), although each result line names its standing agent and head. The
// root, head and meta facts are read from those lines.
func TestOldTranscriptFactsComeFromItsResultLines(t *testing.T) {
	root := t.TempDir()
	const id = "0df0d337094e333e3fadd0ad61129d69"
	gen := "gen:" + hex.EncodeToString([]byte(id))
	lines := []string{
		`{"version":1,"entry_id":"a1","kind":"message","conversation_id":"` + id + `","transcript_id":"` + gen + `","conversation_generation":1,"role":"user","at":"2026-09-24T04:56:46Z","message":{"message_id":"u1","conversation_id":"` + id + `","conversation_generation":1,"role":"user","created_at":"2026-09-24T04:56:46Z","content":[{"type":"text","text":"hi"}]}}`,
		`{"version":1,"entry_id":"a2","kind":"message","conversation_id":"` + id + `","transcript_id":"` + gen + `","conversation_generation":1,"operation_id":"op1","role":"assistant","at":"2026-09-24T04:56:47Z","message":{"message_id":"m1","conversation_id":"` + id + `","conversation_generation":1,"role":"assistant","operation_id":"op1","created_at":"2026-09-24T04:56:47Z","content":[{"type":"text","text":"hello"}]}}`,
		`{"version":1,"entry_id":"a3","kind":"result","conversation_id":"` + id + `","transcript_id":"` + gen + `","operation_id":"op1","at":"2026-09-24T04:56:48Z","result":{"standing_agent_id":"agent:prime:main","conversation_head_id":"head-1","operation_id":"op1"},"input_digest":"d1"}`,
	}
	name := "gen-" + strings.TrimPrefix(gen, "gen:") + ".jsonl"
	if err := os.WriteFile(filepath.Join(root, name), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := conversationFactsFrom(context.Background(), files, id)
	if err != nil {
		t.Fatalf("old transcript is not a conversation: %v", err)
	}
	if facts.StandingAgentID != "agent:prime:main" || facts.HeadID != "head-1" || facts.Generation != 1 || string(facts.Root) != id {
		t.Fatalf("facts = %+v", facts)
	}

	// Witnessed 18:18: a transcript holding only a result line (a first turn
	// that committed no messages) failed the whole catalog. Its head is at
	// generation 0.
	const bare = "32c9fb5cc27b0533db15492652d3df16"
	bareGen := "gen:" + hex.EncodeToString([]byte(bare))
	line := `{"version":1,"entry_id":"b1","kind":"result","conversation_id":"` + bare + `","transcript_id":"` + bareGen + `","operation_id":"op9","at":"2026-10-01T00:00:00Z","result":{"standing_agent_id":"agent:prime:main","conversation_head_id":"head-0","operation_id":"op9"},"input_digest":"d9"}`
	if err := os.WriteFile(filepath.Join(root, "gen-"+strings.TrimPrefix(bareGen, "gen:")+".jsonl"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bareFacts, err := conversationFactsFrom(context.Background(), files, bare)
	if err != nil || bareFacts.HeadID != "head-0" || bareFacts.Generation != 0 {
		t.Fatalf("result-only transcript facts = %+v, %v", bareFacts, err)
	}
}
