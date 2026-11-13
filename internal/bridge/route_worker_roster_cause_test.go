package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rosterNotFound struct{ id string }

func (e *rosterNotFound) Error() string { return fmt.Sprintf("conversation %q not found", e.id) }

// A roster read failure of any error type reaches the log and the reply with
// its cause; a decode failure keeps which file, never the decoder's quote.
func TestWorkerRosterFailureNamesEveryCause(t *testing.T) {
	var syntax *json.SyntaxError
	decodeErr := json.Unmarshal([]byte(`{"state": secret}`), &struct{}{})
	if !errors.As(decodeErr, &syntax) {
		t.Fatalf("setup: %T is not a syntax error", decodeErr)
	}
	cases := []struct {
		name string
		err  error
		want string
		deny string
	}{
		{"untyped pointer", &rosterNotFound{id: "c-1"}, `conversation "c-1" not found`, ""},
		{"wrapped path error", fmt.Errorf("read job: %w", &fs.PathError{Op: "open", Path: "jobs/c-1.json", Err: fs.ErrNotExist}), "open jobs/c-1.json: file does not exist", ""},
		{"wrapped typed", fmt.Errorf("conversation: op-1: %w", seam.TypedError{Code: seam.CodeConversationMissing, Message: "The requested conversation identity is unavailable."}), "conversation: op-1: The requested conversation identity is unavailable.", "ERR-"},
		{"wrapped decode", fmt.Errorf("decode jobs/c-1.json: %w", decodeErr), "decode jobs/c-1.json: the retained record is not valid JSON at byte", "invalid character"},
	}
	for _, tc := range cases {
		_, cause := workerRosterFailureCause(tc.err)
		if !strings.Contains(cause, tc.want) || (tc.deny != "" && strings.Contains(cause, tc.deny)) {
			t.Errorf("%s: cause %q, want it to contain %q and not %q", tc.name, cause, tc.want, tc.deny)
		}
	}
}
