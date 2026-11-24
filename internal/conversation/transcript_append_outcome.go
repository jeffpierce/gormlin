package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
)

// TranscriptAppendError preserves the exact attempted line when an append failed.
// MayHaveWritten is false for every failure this package produces: a failed write
// is cut back out of the file (transcript_append_write.go), and a Sync that failed
// after the write is not an error at all.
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
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = transcriptFileSync(file)
	return errors.Join(err, file.Close())
}

// ReconcileOperatorFact answers from this process's own state whether the exact
// attempted fact is in the transcript. Absence is safe to retry (an append of an
// entry that exists is idempotent); a different payload under the same entry is
// an error.
func ReconcileOperatorFact(ctx context.Context, conversationID, name string, value any, cause error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := operatorFactName(name); err != nil {
		return false, err
	}
	return reconcileTranscriptFact(ctx, conversationID, name, value, cause)
}

// reconcileTranscriptFact is the exact-write lookup shared by transcript fact
// owners: is the fact the failed append attempted in this process's state? This
// process is the only writer of its transcripts and records a line in its state
// as soon as the bytes are written (a Sync that failed afterwards is retried in
// the background, transcript_append_write.go), so the answer comes from memory.
// It reads no file, syncs nothing and re-parses nothing. It grants no authority
// to append a new fact.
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
	defer files.lockConv(conversationID, "reconcile_fact")()
	state, _, _, err := files.state(conversationID)
	if err != nil {
		return false, err
	}
	line, found := state.byID[attempted.EntryID]
	if !found {
		return false, nil
	}
	if line.Kind != factKinds || line.Fact != name || !sameTranscriptJSON(line.Value, raw) {
		return false, errors.New("the saved transcript entry differs from the attempted entry")
	}
	return true, nil
}
