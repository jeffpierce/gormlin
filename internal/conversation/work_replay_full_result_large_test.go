package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The accepted child-source contract permits at most 8 MiB per encoded
// payload. These fixtures exercise the actual retained reader on both sides.
func TestRetainedWorkFullResultPayloadBoundary(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		name := "within-source-bound"
		if oversized {
			name = "over-source-bound"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			h, err := homes.Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			s := NewStore(h, nil)
			if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
				t.Fatal(err)
			}
			manifest := writeColdWorkFixture(t, ctx, s)
			entry := manifest.Entries[0]
			// Restart candidates are minted only for assignments loaded at boot.
			dropProcessChildState(t, s)
			s = NewStore(h, nil)
			if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
				t.Fatal(err)
			}
			candidates, err := s.RestartChildCandidates()
			if err != nil {
				t.Fatal(err)
			}
			var producer *WorkProducer
			for _, candidate := range candidates {
				if candidate.Origin == entry.Admission.WorkOriginID {
					producer, err = s.OpenRestartedMessageProducer(ctx, candidate)
					break
				}
			}
			if err != nil || producer == nil {
				t.Fatalf("producer unavailable: %v", err)
			}
			bodySize := seam.MaxJournalPayload - 4096
			if oversized {
				bodySize = seam.MaxJournalPayload + 4096
			}
			text := strings.Repeat("x", bodySize)
			response := seam.TextContent(text)
			result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: entry.Accepted.OperationID,
				Causal: seam.Causal{CommandID: entry.Command.CommandID}, CreatedAt: time.Now().UTC()},
				ConversationID: entry.Accepted.ConversationID, StandingAgentID: entry.Accepted.StandingAgentID,
				MessageID: entry.Accepted.MessageID, MessageGeneration: entry.Accepted.MessageGeneration,
				ReceiptID: entry.Accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &response}
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if (len(raw) > seam.MaxJournalPayload) != oversized {
				t.Fatalf("unexpected encoded size %d", len(raw))
			}
			if _, err = s.transcriptFiles.AppendResult(ctx, string(result.ConversationID), string(result.OperationID), int64(entry.Command.Target.Generation), raw, nil, nil); err != nil {
				t.Fatal(err)
			}
			got, _, readErr := s.readRetainedWorkFullResult(ctx, producer, entry.Command, result.OperationID, result.ReceiptID)
			if oversized {
				if readErr == nil || got.Response != nil {
					t.Fatalf("oversized source exposed partial result: err=%v", readErr)
				}
				return
			}
			if readErr != nil || got.Response == nil || len(got.Response.Blocks) != 1 || got.Response.Blocks[0].Text != text {
				t.Fatalf("within-bound result lost data: err=%v", readErr)
			}
		})
	}
}
