package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func TestBootStoreHandoffPublishesChatBeforeUsageAndRecovery(t *testing.T) {
	log, _ := testBootLog()
	stages, _ := okStages()
	usageStore := new(usage.Store)
	usageMayFinish := make(chan struct{})
	settleMayFinish := make(chan struct{})
	childrenStarted := make(chan *conversation.Store, 1)
	childrenMayFinish := make(chan struct{})
	stages.usage = func() *usage.Store { <-usageMayFinish; return usageStore }
	stages.settle = func() (string, error) { <-settleMayFinish; return "", nil }
	stages.childOrigins = func(store *conversation.Store) error {
		childrenStarted <- store
		<-childrenMayFinish
		return nil
	}
	handoff := startBootStores(stages, log)
	allowUsage := sync.OnceFunc(func() { close(usageMayFinish) })
	allowSettle := sync.OnceFunc(func() { close(settleMayFinish) })
	allowChildren := sync.OnceFunc(func() { close(childrenMayFinish) })
	t.Cleanup(func() {
		allowUsage()
		allowSettle()
		allowChildren()
		handoff.join()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	chat, err := handoff.waitChat(ctx)
	if err != nil || chat.transcripts == nil || chat.standing.ConversationID != "main" {
		t.Fatalf("early chat = %+v, %v", chat, err)
	}
	select {
	case <-childrenStarted:
		t.Fatal("child origins ran before job settlement")
	default:
	}

	cancelled, cancelWait := context.WithCancel(ctx)
	cancelWait()
	if _, err := handoff.waitAll(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled all-store wait = %v", err)
	}
	allowSettle()
	select {
	case store := <-childrenStarted:
		if store != chat.transcripts {
			t.Fatal("child origins got a different transcript authority")
		}
	case <-ctx.Done():
		t.Fatal("child origins did not start after settlement")
	}
	allowUsage()
	select {
	case <-handoff.allDone:
		t.Fatal("full join completed while child origins were still active")
	default:
	}
	allowChildren()
	all, err := handoff.waitAll(ctx)
	if err != nil || all.usage != usageStore || all.transcripts != chat.transcripts || all.standing != chat.standing {
		t.Fatalf("all stores = %+v, %v", all, err)
	}
}
