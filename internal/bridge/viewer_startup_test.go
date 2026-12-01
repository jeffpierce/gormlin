package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStartupViewerPromotesWithOrderedFrameCatchup(t *testing.T) {
	page := &viewerPromotionPage{postingFull: make(chan struct{}), allowFull: make(chan struct{})}
	allowFull := sync.OnceFunc(func() { close(page.allowFull) })
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	fanout := NewStateFanout(nil)
	defer fanout.Close()

	authority := &fakeAuthority{}
	normal := startupNormalDeps(lanes, authority)
	attachment := seam.ConversationAttachment{EndpointID: normal.Endpoint.EndpointID, AttachmentID: "attachment",
		ConversationID: "saved", Revision: 1}
	normal.Conversations = &viewerPromotionStore{attachment: attachment}
	normal.Journal = &viewerPromotionJournal{attachment: attachment}
	ready := hostwire.HostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "incarnation", Endpoint: normal.Endpoint}
	earlyReady := ready
	earlyReady.ChatOnly = true
	early := Deps{Conversations: normal.Conversations, Journal: normal.Journal, Lanes: lanes, Endpoint: normal.Endpoint,
		ChatFirstPaint: func(seam.OpaqueID, map[string]any) { t.Error("viewer released desktop paint gate") }}
	viewer, err := NewStartupViewerSession(page, early, earlyReady)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Retire(context.Background())
	defer allowFull()
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}

	paint := seam.UIEvent{Level: seam.UIEventInfo, Event: chatFirstPaintEvent, Surface: seam.UISurfaceChat, ConversationID: string(attachment.ConversationID)}
	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "paint", paint))
	if got := waitReply(t, &page.startupPage, "paint"); got.Schema != SchemaUIEvent {
		t.Fatalf("paint gave %#v", got)
	}
	page.invoke("command", rawEnvelope(t, SchemaMessageSend, "early-send", map[string]any{
		"conversation_id": attachment.ConversationID, "attachment_id": attachment.AttachmentID,
		"attachment_revision": attachment.Revision, "expected_binding": seam.BindingIntent{},
	}))
	page.invoke("query", catalogEnvelope(t, "early-catalog", ""))
	if got := waitReply(t, &page.startupPage, "early-send"); got.Payload["cause_type"] != string(seam.RefusalStartupIncomplete) {
		t.Fatalf("early-send gave %#v", got)
	}
	if _, replied := replyFor(t, &page.startupPage, "early-catalog"); replied {
		t.Fatal("early catalog read was answered before its owner was ready")
	}

	page.invoke("query", rawEnvelope(t, SchemaConversationHydrate, "hydrate", seam.ConversationHydrateRequest{}))
	if got := waitReply(t, &page.startupPage, "hydrate"); got.Payload["snapshot_sequence"] != float64(23) {
		t.Fatalf("early hydrate gave %#v", got)
	}
	stopped := NewStateFanout(nil)
	stopped.Close()
	if err := viewer.Publish(normal, ready, stopped); !errors.Is(err, ErrStateFanoutClosed) {
		t.Fatalf("closed fanout publication gave %v", err)
	}
	if n := len(page.snapshot()); n != 4 {
		t.Fatalf("early publisher or failed publication posted extra messages: %d", n)
	}

	published := make(chan error, 1)
	go func() { published <- viewer.Publish(normal, ready, fanout) }()
	select {
	case <-page.postingFull:
	case <-time.After(2 * time.Second):
		t.Fatal("publication never attempted full Ready")
	}
	if !fanout.TryChanged(seam.StateTopicConversationFrames, "another-conversation", 24) {
		t.Error("publisher did not subscribe before enqueueing full Ready")
	}
	// Allow a pending publisher to reach its delivery window while Ready is
	// deliberately held. Only its delivery gate should keep it off the wire.
	time.Sleep(2 * StatePushWindow)
	if n := len(page.snapshot()); n != 4 {
		t.Errorf("fanout posted before full Ready: %d messages", n)
	}
	allowFull()
	if err := <-published; err != nil {
		t.Fatal(err)
	}
	posts := waitStartup(t, &page.startupPage, 8)
	first := decodeReply(t, posts[0])
	var full replyView
	for _, post := range posts {
		msg := decodeReply(t, post)
		if msg.Schema == hostwire.SchemaHostReady && msg.Payload["chat_only"] == nil {
			full = msg
			break
		}
	}
	if first.Schema != hostwire.SchemaHostReady || first.Payload["chat_only"] != true ||
		full.Schema != hostwire.SchemaHostReady || full.Payload["chat_only"] != nil ||
		first.Payload["host_incarnation"] != full.Payload["host_incarnation"] {
		t.Fatalf("unexpected readiness sequence: %#v, %#v", first, full)
	}
	for _, msg := range []replyView{first, full} {
		if endpoint, ok := msg.Payload["endpoint"].(map[string]any); !ok || endpoint["endpoint_id"] != string(normal.Endpoint.EndpointID) {
			t.Fatalf("Ready changed endpoint: %#v", msg)
		}
	}
	var sawEarlyCatalog, sawPushed, sawInvalidation bool
	for _, post := range posts {
		msg := decodeReply(t, post)
		switch msg.Schema {
		case SchemaConversationCatalog:
			sawEarlyCatalog = sawEarlyCatalog || msg.Corr == "early-catalog"
		case seam.SchemaViewerFramePage:
			sawPushed = msg.Payload["after_sequence"] == float64(23)
		case seam.SchemaStateChanged:
			sawInvalidation = msg.Payload["scope"] == "another-conversation"
		}
	}
	if !sawEarlyCatalog {
		t.Fatal("queued startup catalog read was not routed after readiness")
	}
	if !sawInvalidation {
		t.Fatal("full viewer missed its fanout invalidation")
	}
	if !sawPushed {
		t.Fatal("full viewer lost its early frame cursor")
	}
	page.invoke("query", catalogEnvelope(t, "full-catalog", ""))
	if got := waitReply(t, &page.startupPage, "full-catalog"); got.Schema != SchemaConversationCatalog {
		t.Fatalf("full viewer did not route catalog retry: %#v", got)
	}
	if err := viewer.Publish(normal, ready, fanout); err == nil {
		t.Fatal("viewer accepted repeat publication")
	}
	if page.registrations != 1 || len(page.snapshot()) != 9 {
		t.Fatal("publication changed the page handler or emitted an extra reply")
	}
	if err := viewer.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fanout.TryChanged(seam.StateTopicConversationFrames, string(attachment.ConversationID), 25) {
		t.Fatal("retired viewer still accepted fanout")
	}
}

type viewerPromotionPage struct {
	startupPage
	postingFull, allowFull chan struct{}
}

func (p *viewerPromotionPage) Close() error { return nil }

func (p *viewerPromotionPage) PostToPage(module seam.ModuleName, kind string, payload any) error {
	if env, ok := payload.(outboundPayload); ok && env.SchemaVersion == hostwire.SchemaHostReady {
		if ready, ok := env.Inner.(hostwire.HostReady); ok && !ready.ChatOnly {
			close(p.postingFull)
			<-p.allowFull
		}
	}
	return p.startupPage.PostToPage(module, kind, payload)
}

type viewerPromotionStore struct {
	startupChatStore
	attachment seam.ConversationAttachment
}

func (*viewerPromotionStore) ReadConversationSelection(context.Context, seam.SurfaceEndpoint) (seam.ConversationSelection, error) {
	return seam.ConversationSelection{}, nil
}

func (*viewerPromotionStore) SetConversationSelection(context.Context, seam.ConversationSelectionCommand) (seam.ConversationSelectionMutation, error) {
	return seam.ConversationSelectionMutation{}, nil
}

func (s *viewerPromotionStore) ValidateAttachment(context.Context, seam.AttachmentCoordinate) (seam.ConversationAttachment, error) {
	return s.attachment, nil
}

type viewerPromotionJournal struct {
	startupJournalStub
	attachment seam.ConversationAttachment
}

func (j *viewerPromotionJournal) HydrateConversation(_ context.Context, q seam.ConversationHydrateRequest) (seam.ConversationHydration, error) {
	if !q.SkipModelChoice || q.Endpoint.EndpointID != j.attachment.EndpointID {
		return seam.ConversationHydration{}, errors.New("hydrate did not use qualified startup owner")
	}
	return seam.ConversationHydration{Attachment: j.attachment, SnapshotSequence: 23}, nil
}

func (j *viewerPromotionJournal) ReadFrames(_ context.Context, coord seam.AttachmentCoordinate, after int64, _ int) (seam.ConversationFramePage, error) {
	if after != 23 {
		return seam.ConversationFramePage{}, errors.New("frame read lost the early hydration cursor")
	}
	return seam.ConversationFramePage{Attachment: j.attachment, ThroughSequence: 24, Frames: []seam.ConversationFrame{{
		FrameCoordinate: seam.FrameCoordinate{ConversationID: coord.ConversationID, ConversationSequence: 24},
		SchemaVersion:   "viewer.test.frame.v1", Payload: json.RawMessage("{}"),
	}}}, nil
}

func TestStartupViewerBoundsQueuedRequestsAndLogsRetirementDrops(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	ready := hostwire.HostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "incarnation", Endpoint: normal.Endpoint}
	earlyReady := ready
	earlyReady.ChatOnly = true
	page := &viewerPromotionPage{postingFull: make(chan struct{}), allowFull: make(chan struct{})}
	early := Deps{Conversations: normal.Conversations, Journal: normal.Journal, Lanes: lanes, Endpoint: normal.Endpoint, Log: log}
	viewer, err := NewStartupViewerSession(page, early, earlyReady)
	if err != nil {
		t.Fatal(err)
	}
	viewer.waitBound = 10 * time.Millisecond
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}

	page.invoke("query", catalogEnvelope(t, "expired-catalog", ""))
	expired := waitReply(t, &page.startupPage, "expired-catalog")
	if expired.Payload["cause_type"] != string(seam.RefusalStartupIncomplete) ||
		!strings.Contains(expired.Payload["message"].(string), "Gormlin is still starting up") {
		t.Fatalf("expired startup read did not receive the existing plain refusal: %#v", expired.Payload)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "owner_not_ready") ||
		!strings.Contains(logs.String(), "correlation_id=expired-catalog") {
		t.Fatalf("expired startup request warning missing: %s", logs.String())
	}

	viewer.waitBound = time.Minute
	page.invoke("query", catalogEnvelope(t, "retired-catalog", ""))
	if err := viewer.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "viewer startup request dropped") ||
		!strings.Contains(logs.String(), "cause=viewer_retired") ||
		!strings.Contains(logs.String(), "correlation_id=retired-catalog") {
		t.Fatalf("retired queue drop receipt missing: %s", logs.String())
	}
}

func TestStartupExpiryRemovesTheRequestWhoseTimerFired(t *testing.T) {
	at := time.Now()
	first := Envelope{CorrelationID: "first"}
	second := Envelope{CorrelationID: "second"}
	page := &startupPage{}
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	session := &ViewerSession{
		router:  &Router{ch: page, log: log},
		log:     log,
		opened:  at,
		waiting: []viewerRequest{{id: 1, env: first, at: at}, {id: 2, env: second, at: at}},
	}

	session.expireStartupRequest(2, second)
	if len(session.waiting) != 1 || session.waiting[0].env.CorrelationID != "first" {
		t.Fatalf("expiration removed the wrong queued request: %#v", session.waiting)
	}
}

func TestStartupHandlerDoesNotQueueAfterViewerRetires(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	ready := hostwire.HostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "incarnation", Endpoint: normal.Endpoint}
	earlyReady := ready
	earlyReady.ChatOnly = true
	early := Deps{Conversations: normal.Conversations, Journal: normal.Journal, Lanes: lanes, Endpoint: normal.Endpoint, Log: log}
	page := &viewerPromotionPage{postingFull: make(chan struct{}), allowFull: make(chan struct{})}
	viewer, err := NewStartupViewerSession(page, early, earlyReady)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Retire(context.Background())
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}
	viewer.mu.Lock()
	viewer.fenceLocked(ErrViewerRetired)
	viewer.mu.Unlock()

	viewer.handleEarly("query", catalogEnvelope(t, "late-read", ""), early)
	if len(viewer.waiting) != 0 {
		if viewer.waiting[0].timer != nil {
			viewer.waiting[0].timer.Stop()
		}
		t.Fatalf("retired viewer queued a startup request: %#v", viewer.waiting)
	}
	if !strings.Contains(logs.String(), "cause=viewer_retired") {
		t.Fatalf("retired request drop cause missing: %s", logs.String())
	}
}
