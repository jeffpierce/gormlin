package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"testing"
)

// A large unrelated message must not be retained in replay-reader memory.
func TestWorkReplayStreamsLargeUnrelatedMessage(t *testing.T) {
	ctx := context.Background()
	s, files, cmd, accepted, origin := workReplayFixture(t)
	raw, _ := json.Marshal(accepted)
	if _, err := files.AppendWorkAdmission(ctx, "conv", "operation", 1, raw, origin, cmd); err != nil {
		t.Fatal(err)
	}
	path, transcriptID, err := files.path("conv")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(f, `{"message":{"content":"`)
	chunk := bytes.Repeat([]byte("x"), 64<<10)
	for i := 0; err == nil && i < 2065; i++ { // More than the old 128 MiB ceiling.
		_, err = f.Write(chunk)
	}
	if err == nil {
		_, err = fmt.Fprintf(f, `","role":"user","conversation_generation":1,"conversation_id":"conv","message_id":"large"},"role":"user","conversation_generation":1,"transcript_id":%q,"conversation_id":"conv","kind":"message","entry_id":"large-entry","version":1}`+"\n", transcriptID)
	}
	if err == nil {
		_, err = fmt.Fprint(f, `{"result":{"response":{"blocks":[{"type":"text","text":"`)
	}
	for i := 0; err == nil && i < 300; i++ { // Selected result exceeds the former 16 MiB limit.
		_, err = f.Write(chunk)
	}
	if err == nil {
		_, err = fmt.Fprintf(f, `"}]},"schema_version":"gormlin.message.result.v1","operation_id":"operation","causal":{"command_id":"cmd"},"conversation_id":"conv","standing_agent_id":"agent","message_id":"message","message_generation":1,"receipt_id":"receipt","outcome":"interrupted"},"operation_id":"operation","conversation_generation":1,"transcript_id":%q,"conversation_id":"conv","kind":"result","entry_id":"large-result","version":1}`+"\n", transcriptID)
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("write fixture: %v; close: %v", err, closeErr)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := s.readRetainedWorkAdmission(ctx, "conv", "origin", "cmd", 1)
	runtime.ReadMemStats(&after)
	if err != nil || !got.Found || got.Result == nil || got.Result.Outcome != "interrupted" {
		t.Fatalf("read large message and result: found=%v result=%+v err=%v", got.Found, got.Result, err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 32<<20 {
		t.Fatalf("reader allocated %d bytes for an unrelated message", allocated)
	}
}
