package conversation

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// walkAppendContext runs append once, the first time the retained-history walk
// checks its context: the moment a reply streaming in another conversation
// lands while a work send reads every retained transcript.
type walkAppendContext struct {
	context.Context
	once   sync.Once
	append func()
}

func (c *walkAppendContext) Err() error {
	if pc, _, _, ok := runtime.Caller(1); ok {
		if fn := runtime.FuncForPC(pc); fn != nil && (strings.HasSuffix(fn.Name(), ".walkRetainedWorkHome") || strings.HasSuffix(fn.Name(), ".readIndexedWorkCommands")) {
			c.once.Do(c.append)
		}
	}
	return c.Context.Err()
}

func TestWorkSendHistoryReadIgnoresAnotherConversationsAppend(t *testing.T) {
	s, producer, dispatch, _, _ := workStopFixture(t)
	forgetCommand(t, dispatch.command.CommandID)
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	appended := false
	ctx := &walkAppendContext{Context: context.Background(), append: func() {
		if err := files.AppendFact(context.Background(), string(producer.identity.ConversationID), "synthetic_change", map[string]bool{"changed": true}); err != nil {
			t.Errorf("append to the parent conversation: %v", err)
		}
		appended = true
	}}
	_, reservation, err := dispatch.ReserveWorkCommand(ctx)
	if !appended {
		t.Fatal("the retained-history walk never ran")
	}
	if err != nil {
		t.Fatalf("an append to another conversation refused the work send: %v", err)
	}
	reservation.Finish(false)
}
