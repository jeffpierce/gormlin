package conversation

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localChoiceCatalogSink struct {
	store *Store
	id    seam.OpaqueID
	mu    sync.Mutex
	calls int
	err   error
}

func (s *localChoiceCatalogSink) Changed(_ seam.StateTopic, _ string, _ int64) {
	_, err := s.store.ListArchivedConversationPage(context.Background(), "")
	if err == nil {
		_, _, err = loadConversationChoice(context.Background(), s.id)
	}
	s.mu.Lock()
	s.calls++
	if err != nil {
		s.err = err
	}
	s.mu.Unlock()
}
func TestLocalChoiceAndCatalogSinkReentry(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	sink := &localChoiceCatalogSink{store: s, id: from.ConversationID}
	s.SetStateChangeSink(sink)
	localFinish(t, func() error {
		return storeConversationChoice(ctx, from.ConversationID, liveModelChoice{window: seam.WindowChoiceFull, revision: 1})
	})
	localFinish(t, func() error {
		_, err := s.catalogAction(ctx, "local-choice", seam.CatalogActionOwner{CommandID: seam.NewOpaqueID()}, nil, func(inner context.Context, _ *seam.ConversationMutation) error {
			_, _, _, err := mutateConversationChoice(inner, from.ConversationID, func(prior liveModelChoice, _ bool) (liveModelChoice, bool) {
				prior.window = seam.WindowChoicePriceLine
				return prior, true
			})
			return err
		})
		return err
	})
	choice, found, err := loadConversationChoice(ctx, from.ConversationID)
	if err != nil || !found || choice.window != seam.WindowChoicePriceLine {
		t.Fatalf("choice=%+v found=%v err=%v", choice, found, err)
	}
	sink.mu.Lock()
	calls, readErr := sink.calls, sink.err
	sink.mu.Unlock()
	if calls < 2 || readErr != nil {
		t.Fatalf("calls=%d err=%v", calls, readErr)
	}
}
