package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// TranscriptAppendError preserves the exact attempted line when an append failed.
// MayHaveWritten marks a failed rollback or an unconfirmed live publication.
// Sync delay alone leaves the canonical append successful.
type TranscriptAppendError struct {
	ConversationID string
	EntryID        string
	MayHaveWritten bool
	Err            error
}

func (e *TranscriptAppendError) Error() string {
	return fmt.Sprintf("append transcript %s entry %s (may_have_written=%t): %v", e.ConversationID, e.EntryID, e.MayHaveWritten, e.Err)
}
func (e *TranscriptAppendError) Unwrap() error { return e.Err }

func sameTranscriptJSON(a, b json.RawMessage) bool {
	var x, y any
	// Raw numbers must retain their exact value rather than round through float64.
	decode := func(raw json.RawMessage, out *any) error {
		var value json.RawMessage
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		return decodeTranscriptJSON(value, out)
	}
	return decode(a, &x) == nil && decode(b, &y) == nil && reflect.DeepEqual(x, y)
}

func syncTranscript(path string) error {
	file, err := openTranscriptSyncFile(path)
	if err != nil {
		return err
	}
	err = transcriptFileSync(file)
	return errors.Join(err, file.Close())
}

// ReconcileOperatorFact checks whether the exact attempted fact was retained.
// Absence requires clean coverage and a different payload is a conflict.
func ReconcileOperatorFact(ctx context.Context, conversationID, name string, value any, cause error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := operatorFactName(name); err != nil {
		return false, err
	}
	return reconcileTranscriptFact(ctx, conversationID, name, value, cause)
}

// The validator reads only the attempted entry from the qualified cut.
func reconcileTranscriptFact(ctx context.Context, conversationID, name string, value any, cause error, fileStores ...*TranscriptFiles) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var attempted *TranscriptAppendError
	if !errors.As(cause, &attempted) {
		return false, cause
	}
	if attempted.ConversationID != conversationID {
		return false, errors.New("the attempted transcript entry belongs to another conversation")
	}
	if !attempted.MayHaveWritten {
		return false, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	files, err := settledFiles(fileStores...)
	if err != nil {
		return false, err
	}
	var retained bool
	err = readTranscriptEvidence(ctx, files, conversationID, "reconcile_fact", transcriptIndexTolerant, func(read *transcriptEvidenceRead) error {
		loc, found, err := read.locate(ctx, attempted.EntryID)
		if err != nil {
			return err
		}
		if !found {
			if tail := read.pin.Metadata().Tail; tail.Cause != "" {
				return sidecarFailure(tail.Cause, nil)
			}
			read.receipt.Outcome = "absent"
			return nil
		}
		line, err := read.line(ctx, loc)
		if err != nil {
			return err
		}
		if line.Kind != factKinds || line.Fact != name || !sameTranscriptJSON(line.Value, raw) {
			return errors.New("the saved transcript entry differs from the attempted entry")
		}
		retained, read.receipt.Outcome = true, "retained"
		return nil
	})
	return retained && err == nil, err
}
