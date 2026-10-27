package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// requireTranscriptFileSchema is retired with the ledger's reference tables;
// kept for the Store's callers until wave C.
func requireTranscriptFileSchema(_ context.Context, _ *ledger.Ledger) error { return nil }

// recordTranscriptRoot is retired: the transcript folder is always
// <data root>/transcripts and nothing records it.
func recordTranscriptRoot(_ context.Context, _ *ledger.Ledger, _ string) error { return nil }
