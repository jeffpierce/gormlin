package palacecrosslink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type recoveryWriter struct {
	seen []seam.PalaceCrosslinkMutation
	err  error
}

func (w *recoveryWriter) MutateCrosslink(_ context.Context, request seam.PalaceCrosslinkMutation) (seam.PalaceCrosslinkReceipt, error) {
	w.seen = append(w.seen, request)
	if w.err != nil {
		return seam.PalaceCrosslinkReceipt{}, w.err
	}
	return seam.PalaceCrosslinkReceipt{CommandID: request.CommandID}, nil
}

func TestMutationRecoveryReturnsTheDispatchedID(t *testing.T) {
	for _, command := range []string{"", `,"command_id":"caller-id"`} {
		t.Run(fmt.Sprintf("explicit=%t", command != ""), func(t *testing.T) {
			writer := &recoveryWriter{err: context.DeadlineExceeded}
			args := `{"action":"unlink","source_db":"prime","source_id":1,"target_db":"vault","target_id":2,"relation_type":"relates_to","class":1` + command + `}`
			_, err := Handler(nil, writer)(context.Background(), tools.ToolCall{Arguments: json.RawMessage(args)})
			var familyErr *Error
			if !errors.As(err, &familyErr) || familyErr.Code != seam.CodeCancelled || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("deadline error = %#v", err)
			}
			if len(writer.seen) != 1 || writer.seen[0].CommandID == "" {
				t.Fatalf("dispatched requests = %#v", writer.seen)
			}
			id := writer.seen[0].CommandID
			if command != "" && id != "caller-id" {
				t.Fatalf("dispatched ID = %q, want caller-id", id)
			}
			if !strings.Contains(familyErr.Message, fmt.Sprintf("%q", id)) || !strings.Contains(familyErr.Message, "not confirmed") {
				t.Fatalf("deadline did not return the actual uncertain command ID: %q", familyErr.Message)
			}
		})
	}
}

func TestMutationRecoveryPreservesRefusalAndPreCancelledCallDoesNotRun(t *testing.T) {
	args := json.RawMessage(`{"action":"unlink","command_id":"known-id","source_db":"prime","source_id":1,"target_db":"vault","target_id":2,"relation_type":"relates_to","class":1}`)
	conflict := seam.TypedError{Code: seam.CodeCommitConflict, Message: "Command payload conflicts"}
	writer := &recoveryWriter{err: conflict}
	_, err := Handler(nil, writer)(context.Background(), tools.ToolCall{Arguments: args})
	var familyErr *Error
	if !errors.As(err, &familyErr) || familyErr.Code != seam.CodeCommitConflict || !strings.Contains(familyErr.Message, "Command payload conflicts") || !strings.Contains(familyErr.Message, `"known-id"`) {
		t.Fatalf("conflict lost code, message, or ID: %#v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Handler(nil, writer)(ctx, tools.ToolCall{Arguments: args})
	if !errors.Is(err, context.Canceled) || len(writer.seen) != 1 {
		t.Fatalf("pre-cancelled call reached writer or lost cancellation: requests=%d err=%v", len(writer.seen), err)
	}
}
