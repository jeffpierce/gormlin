package dag

import (
	"context"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A transcript whose only line is torn holds no rollover link; it neither
// refuses the host's start nor holds a run's ordinary child result back.
func TestTornTranscriptDoesNotHoldDAGResult(t *testing.T) {
	for _, damaged := range []bool{false, true} {
		name := "intact"
		if damaged {
			name = "torn"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			h, err := homestest.Open(t, root, nil)
			if err != nil {
				t.Fatal(err)
			}
			transcripts := filepath.Join(root, "transcripts")
			if err = os.MkdirAll(transcripts, 0700); err != nil {
				t.Fatal(err)
			}
			if damaged {
				filename := "gen-" + hex.EncodeToString([]byte("unknown-successor")) + ".jsonl"
				if err = os.WriteFile(filepath.Join(transcripts, filename), []byte(`{"kind":"fact"`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			conversationStore := conversation.NewStore(h, nil)
			if err = conversationStore.EnableTranscriptFiles(transcripts); err != nil {
				t.Fatalf("host startup: %v", err)
			}
			s := &Store{conversations: conversationStore, log: slog.Default(), closeoutOf: func(seam.OpaqueID) (seam.OpaqueID, bool) { return "", false }}
			id := seam.WorkProducerIdentity{Kind: producerKind, ResourceID: "run"}
			obs := seam.ChildResultObservation{ResultID: "result", Outcome: seam.OutcomeCompleted,
				Source: seam.ChildResultSource{Kind: "provider_result", OperationID: "old-operation", ReceiptID: "receipt"}}
			ok, err := s.effectiveSource(context.Background(), id, "unobserved-origin", obs)
			if err != nil || !ok {
				t.Fatalf("%s: ordinary completed result: effective=%v err=%v", name, ok, err)
			}
			obs.Outcome = seam.OutcomeFailed
			if ok, err = s.effectiveSource(context.Background(), id, "unobserved-origin", obs); err != nil || !ok {
				t.Fatalf("unrelated failed result: effective=%v err=%v", ok, err)
			}
		})
	}
}
