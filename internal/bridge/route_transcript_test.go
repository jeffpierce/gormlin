package bridge

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type transcriptPageStore struct {
	*fakeStore
	transcript seam.Transcript
	older      int
	requested  int
}

func (s *transcriptPageStore) ReadDiagnosticTranscriptPage(_ context.Context, _ seam.OpaqueID, before int) (seam.Transcript, int, error) {
	s.requested = before
	return s.transcript, s.older, nil
}

func TestTranscriptLoadV2PagesAndV1RefusesWithRefreshCause(t *testing.T) {
	transcript := seam.Transcript{Conversation: seam.Conversation{ConversationID: "conv", StandingAgentID: "agent", HeadID: "head", Generation: 20}}
	for _, tc := range []struct {
		name, schema string
		before       int
		older        int
	}{
		{name: "v2 page", schema: SchemaTranscriptLoadPage, before: 12, older: 7},
		{name: "v1 bounded refusal", schema: SchemaTranscriptLoad, older: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := &fakePageChannel{}
			store := &transcriptPageStore{fakeStore: &fakeStore{}, transcript: transcript, older: tc.older}
			lanes := NewLanes(nil)
			defer lanes.Close(context.Background())
			Attach(ch, Deps{Authority: &fakeAuthority{}, Store: store, Lanes: lanes})
			ch.invoke("query", rawEnvelope(t, tc.schema, "corr-page", map[string]any{
				"conversation_id": "conv", "before_generation": tc.before,
			}))
			waitForPosts(t, ch, 1)
			if store.requested != tc.before {
				t.Fatalf("requested before_generation %d, want %d", store.requested, tc.before)
			}
			post := ch.snapshot()[0].payload
			if tc.schema == SchemaTranscriptLoad {
				refusal, ok := post.(errorPayload)
				if !ok || refusal.Payload.CauseDetail != "history_refresh_required" {
					t.Fatalf("v1 refusal = %#v, want typed history_refresh_required", post)
				}
				return
			}
			reply, ok := post.(outboundPayload)
			if !ok || reply.SchemaVersion != SchemaTranscriptLoadPage {
				t.Fatalf("v2 reply = %#v", post)
			}
			page := reply.Inner.(seam.TranscriptPage)
			if !page.HasMore || page.BeforeGeneration != tc.older || page.Generation != 20 {
				t.Fatalf("v2 page cursor/head = %+v", page)
			}
		})
	}
}
