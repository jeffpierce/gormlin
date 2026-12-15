package message

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type ordinaryConversationTranscriptStore struct{ *conversation.Store }

func (s ordinaryConversationTranscriptStore) LoadOrdinaryDispatchTranscript(ctx context.Context, id seam.OpaqueID, floor int) (seam.Transcript, error) {
	if floor <= 0 {
		return s.LoadTranscript(ctx, id)
	}
	return s.LoadTranscriptAfter(ctx, id, floor)
}

func TestReadHistoryAtFloorPropagatesTranscriptReadFailure(t *testing.T) {
	home, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := conversation.NewStore(home, nil)
	transcriptRoot := t.TempDir()
	if err := store.EnableTranscriptFiles(transcriptRoot); err != nil {
		t.Fatal(err)
	}
	id := seam.OpaqueID("broken-transcript")
	path := filepath.Join(transcriptRoot, "gen-"+hex.EncodeToString([]byte(id))+".jsonl")
	if err := os.WriteFile(path, []byte("{malformed json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &Authority{store: ordinaryConversationTranscriptStore{Store: store}}
	got, err := a.readHistoryAtFloor(context.Background(), id, seam.ExecutionModeOrdinary, 0)
	if err == nil {
		t.Fatal("read error = nil, want the underlying legacy transcript parse failure")
	}
	if len(got.Entries) != 0 {
		t.Fatalf("failed read returned %d entries", len(got.Entries))
	}
	if errors.Is(err, seam.TypedError{Code: seam.CodeGenerationStale}) {
		t.Fatalf("read error was rewritten as CodeGenerationStale: %v", err)
	}
}
