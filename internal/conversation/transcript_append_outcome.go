package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
)

// TranscriptAppendError preserves the exact attempted line when an append did
// not return a durable acknowledgement. Readback alone does not prove Sync.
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

func (f *TranscriptFiles) markTranscriptUncertain(conversationID string) {
	delete(f.open, conversationID)
	if f.uncertain == nil {
		f.uncertain = map[string]bool{}
	}
	if f.uncertainEpoch == nil {
		f.uncertainEpoch = map[string]uint64{}
	}
	f.uncertainEpoch[conversationID]++
	f.uncertain[conversationID] = true
}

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
	err = file.Sync()
	return errors.Join(err, file.Close())
}

// ReconcileOperatorFact only acknowledges this exact attempted snapshot after a
// fresh disk read and successful Sync. Absence is safe to retry; unreadable or
// conflicting evidence remains uncertain and must not authorize downstream work.
func ReconcileOperatorFact(ctx context.Context, conversationID, name string, value any, cause error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := operatorFactName(name); err != nil {
		return false, err
	}
	return reconcileTranscriptFact(ctx, conversationID, name, value, cause)
}

// reconcileTranscriptFact is the private exact-write readback shared by
// transcript fact owners. It grants no authority to append a new fact.
func reconcileTranscriptFact(ctx context.Context, conversationID, name string, value any, cause error, fileStores ...*TranscriptFiles) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var attempted *TranscriptAppendError
	if !errors.As(cause, &attempted) {
		return false, cause
	}
	if attempted.ConversationID != conversationID {
		return false, errors.New("fact reconciliation conversation mismatch")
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
	finishMutation := beginTranscriptMutation(files)
	defer finishMutation()
	files.mu.Lock()
	defer files.mu.Unlock()
	path, id, err := files.path(conversationID)
	if err != nil {
		return false, err
	}
	delete(files.open, conversationID)
	state, err := loadTranscriptFile(path, conversationID, id)
	if err != nil {
		return false, err
	}
	line, found := state.byID[attempted.EntryID]
	if !found {
		return false, nil
	}
	if line.Kind != factKinds || line.Fact != name || !sameTranscriptJSON(line.Value, raw) {
		return false, errors.New("fact reconciliation payload mismatch")
	}
	if err := syncTranscript(path); err != nil {
		return false, err
	}
	delete(files.uncertain, conversationID)
	files.open[conversationID] = state
	return true, nil
}
