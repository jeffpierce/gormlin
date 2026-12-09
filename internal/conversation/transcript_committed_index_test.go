package conversation

import (
	"context"
	"encoding/json"
	"testing"
)

// Exercise the reference-only path on the existing synthetic legacy corpus,
// checking every publication prefix, including sticky refusals.
func TestCommittedIndexMatchesLegacyCorpus(t *testing.T) {
	for name, build := range transcriptCorpus() {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			id := "indexed-corpus-" + name
			lines := build(id)
			fold := newCommittedIndexFold(id)
			var firstRefusal int
			for i, line := range lines {
				position := transcriptIndexPosition{
					EntryID: line.EntryID, Ordinal: i + 1, Kind: line.Kind, Role: line.Role,
					OperationID: line.OperationID, Generation: line.ConversationGeneration, At: line.At,
				}
				if line.Message != nil {
					position.MessageID = line.Message.MessageID
				}
				complete := transcriptIndexCompleteLine{Line: line, Position: position}
				want, refusal := referenceProjectCommitted(id, lines[:i+1])
				if refusal != nil && firstRefusal == 0 {
					firstRefusal = position.Ordinal
				}
				if line.Kind == "result" || (line.Kind == factKinds && line.Fact == factHead) {
					if err := fold.PreflightAppend(ctx, complete); (err != nil) != (refusal != nil) {
						t.Fatalf("ordinal %d preflight error = %v, reference = %v", position.Ordinal, err, refusal)
					}
				}
				if err := fold.Apply(ctx, complete); err != nil {
					t.Fatal(err)
				}
				if fold.root.Refusal.Ordinal != firstRefusal {
					t.Fatalf("ordinal %d: first refusal = %d, want %d", position.Ordinal, fold.root.Refusal.Ordinal, firstRefusal)
				}
				if d := sameProjection(want, fold.fold.p); d != "" {
					t.Fatalf("ordinal %d: %s", position.Ordinal, d)
				}
				if len(fold.fold.p.lines) != 0 {
					last := fold.fold.p.lines[len(fold.fold.p.lines)-1]
					if len(last.Message.Content) != 0 {
						t.Fatal("committed metadata retained canonical content")
					}
				}
				pages := fold.takePages()
				for _, raw := range pages {
					if !json.Valid(raw) {
						t.Fatal("committed section generated an invalid page")
					}
				}
			}
		})
	}
}
