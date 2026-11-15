package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childPublicationReentrySink struct {
	once sync.Once
	run  func()
}

func (s *childPublicationReentrySink) Changed(_ seam.StateTopic, _ string, _ int64) {
	s.once.Do(s.run)
}

// Exercise the later-operation reader and the production fan-in decision with
// real journal frames and a local jobs home, without contacting a provider.
func TestFollowupChildResultUsesCanonicalReport(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	conversation := seam.NewOpaqueID()
	origin := seam.NewOpaqueID()
	first, later := seam.NewOpaqueID(), seam.NewOpaqueID()
	child := seam.ConversationCoordinate{ConversationID: conversation, StandingAgentID: "agent"}
	accepted := func(operation seam.OpaqueID) seam.Accepted {
		return seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation},
			ConversationID: conversation, StandingAgentID: child.StandingAgentID, State: seam.AcceptanceAccepted,
			MessageID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}
	}
	firstAccepted, laterAccepted := accepted(first), accepted(later)
	guiOrigin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		ConversationID: conversation, Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}}}
	for _, item := range []seam.Accepted{firstAccepted, laterAccepted} {
		if err = admitDispatchIntent(dispatchIntent{OperationID: string(item.OperationID), ConversationID: string(conversation),
			CommandJSON: "{}", State: "completed", Accepted: item, Origin: guiOrigin}); err != nil {
			t.Fatal(err)
		}
		if _, err = storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conversation},
			OperationID: item.OperationID, EventKey: "accepted", SchemaVersion: seam.SchemaAccepted}); err != nil {
			t.Fatal(err)
		}
	}
	work.mu.Lock()
	work.origins[origin] = workOriginEntry{}
	work.invocations[origin] = []workInvocationStored{{OperationID: string(first), Invocation: seam.WorkInvocation{Accepted: firstAccepted}}}
	work.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.origins, origin)
		delete(work.invocations, origin)
		work.mu.Unlock()
		journal.mu.Lock()
		delete(journal.intents, string(first))
		delete(journal.intents, string(later))
		journal.mu.Unlock()
		frameStore.mu.Lock()
		delete(frameStore.byID, string(conversation))
		delete(frameStore.byKey, workFrameKey{first, "accepted"})
		delete(frameStore.byKey, workFrameKey{later, "accepted"})
		delete(frameStore.byKey, workFrameKey{later, "result"})
		frameStore.mu.Unlock()
	})
	response := &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, ProviderItemID: "progress", Text: "commentary only"}}}
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: later, CreatedAt: time.Now().UTC()},
		ReceiptID: seam.NewOpaqueID(), Outcome: seam.OutcomeCompleted, Response: response, FinalAssistantReport: &seam.AssistantReportReference{Kind: seam.AssistantReportUnavailable}}
	writeResult := func() {
		raw, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		frameStore.mu.Lock()
		delete(frameStore.byKey, workFrameKey{later, "result"})
		frameStore.mu.Unlock()
		if _, frameErr := storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conversation},
			OperationID: later, EventKey: "result", SchemaVersion: seam.SchemaResult, Payload: raw}); frameErr != nil {
			t.Fatal(frameErr)
		}
	}
	resolve := func() (seam.ChildResultObservation, error) {
		obs := seam.ChildResultObservation{ChildWorkOriginID: origin, Child: child,
			Producer: seam.WorkProducerIdentity{Kind: MessageWorkProducerKind}, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: later}}
		err := resolveConversationResult(ctx, &WorkProducer{store: store}, childOriginEvidence{Receipt: seam.ChildAdmission{Child: child}}, &obs)
		return obs, err
	}
	writeResult()
	obs, err := resolve()
	if err != nil {
		t.Fatal(err)
	}
	if obs.OriginalOperationID != first || obs.FinalAssistantReport == nil || obs.FinalAssistantReport.Kind != seam.AssistantReportUnavailable || obs.FinalAssistantContent != nil {
		t.Fatalf("unavailable follow-up report: %+v", obs)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "running-command", Kind: "command", State: jobfiles.StateRunning,
		Owner: jobfiles.Owner{ConversationID: string(conversation)}}); err != nil {
		t.Fatal(err)
	}
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent-agent", HeadID: seam.NewOpaqueID()}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal",
		ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	rec := childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Child: child, Destination: parent, Producer: identity}}
	childBody, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(origin), Kind: childJobKind, State: jobfiles.StateDone, Body: childBody}); err != nil {
		t.Fatal(err)
	}
	producer, err := store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	observation, err := store.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ChildWorkOriginID: origin, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: later, ReceiptID: result.ReceiptID}})
	if err != nil {
		t.Fatal(err)
	}
	command := seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ResultID: observation.ResultID, Parent: parent, ExpectedConfigRevision: 1}
	// A second retained result in the same Store demonstrates that a blocked
	// accounting callback does not hold up an unrelated publication.
	second := observation
	second.ResultID, second.ReceiptID, second.ResultSequence = seam.NewOpaqueID(), seam.NewOpaqueID(), observation.ResultSequence+1
	second.Source.OperationID, second.Source.ReceiptID = seam.NewOpaqueID(), seam.NewOpaqueID()
	if err = store.updateChildJobBody(origin, func(r *childOriginRecord) { r.Results = append(r.Results, second) }); err != nil {
		t.Fatal(err)
	}
	st, err := store.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.results[second.ResultID] = second
	st.mu.Unlock()
	secondCommand := command
	secondCommand.CommandID, secondCommand.ResultID = seam.NewOpaqueID(), second.ResultID
	notificationDone := make(chan error, 1)
	h.Jobs.SetStateChangeSink(&childPublicationReentrySink{run: func() {
		if verification, verifyErr := h.Jobs.BeginDeleteVerification(string(origin)); verifyErr == nil {
			verification.Cancel()
			notificationDone <- errors.New("job owner was released before its notification")
			return
		}
		_, notifyErr := store.PublishChildResult(ctx, producer, secondCommand)
		notificationDone <- notifyErr
	}})
	hookEntered, hookRelease := make(chan struct{}), make(chan struct{})
	type publicationResult struct {
		publication seam.ChildResultPublication
		err         error
	}
	publicationDone := make(chan publicationResult, 1)
	reentryDone := make(chan error, 1)
	otherDone := make(chan error, 1)
	hookFailure := errors.New("synthetic accounting failure")
	go func() {
		pub, publishErr := store.PublishChildResultWithHook(ctx, producer, command, func(context.Context, seam.ChildResultDisposition) error {
			_, reentryErr := store.PublishChildResult(ctx, producer, command)
			reentryDone <- reentryErr
			_, otherErr := store.PublishChildResult(ctx, producer, secondCommand)
			otherDone <- otherErr
			close(hookEntered)
			<-hookRelease
			return hookFailure
		})
		publicationDone <- publicationResult{pub, publishErr}
	}()
	select {
	case reentryErr := <-reentryDone:
		if reentryErr == nil {
			t.Fatal("same-result reentry claimed completion while its accounting hook was still running")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("same-result reentry blocked the publication hook")
	}
	select {
	case otherErr := <-otherDone:
		if otherErr != nil {
			t.Fatalf("unrelated result could not publish from the accounting callback: %v", otherErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("accounting callback blocked unrelated result publication")
	}
	select {
	case notifyErr := <-notificationDone:
		if notifyErr != nil {
			t.Fatalf("job notification could not reenter publication: %v", notifyErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("job notification blocked on child or publication locks")
	}
	<-hookEntered
	verification, verifyErr := h.Jobs.BeginDeleteVerification(string(origin))
	if verifyErr == nil {
		verification.Cancel()
		close(hookRelease)
		<-publicationDone
		t.Fatal("deletion verification began during the quiet publication hook")
	}
	close(hookRelease)
	completed := <-publicationDone
	if !errors.Is(completed.err, hookFailure) {
		t.Fatalf("failed accounting was not retained for retry: %v", completed.err)
	}
	st.mu.Lock()
	pendingQuiet := st.quiet[observation.ResultID]
	st.mu.Unlock()
	if !pendingQuiet.HookPending || pendingQuiet.ReceiptID == "" {
		t.Fatalf("quiet result lost its pending accounting identity: %+v", pendingQuiet)
	}
	quiet, err := store.PublishChildResultWithHook(ctx, producer, command, func(context.Context, seam.ChildResultDisposition) error { return nil })
	if err != nil || quiet.ReceiptID != pendingQuiet.ReceiptID {
		t.Fatalf("quiet accounting retry changed identity: %+v %v", quiet, err)
	}
	retained, err := store.PublishChildResult(ctx, producer, command)
	if err != nil || quiet.ReceiptID == "" || retained.ReceiptID != quiet.ReceiptID || quiet.Wake.WorkOriginID != "" {
		t.Fatalf("quiet replay created a wake or changed receipt: first=%+v replay=%+v err=%v", quiet, retained, err)
	}
	delivery := shapeChildDelivery(obs)
	if delivery.Transcript.FinalText != "absent" || store.decideChildWake(obs, delivery.Transcript).Wake {
		t.Fatal("commentary incorrectly woke the parent")
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "running-command", Kind: "command", State: jobfiles.StateDone,
		Owner: jobfiles.Owner{ConversationID: string(conversation)}}); err != nil {
		t.Fatal(err)
	}
	if decision := store.decideChildWake(obs, delivery.Transcript); !decision.Wake || decision.Reason != wakeReasonIdle {
		t.Fatalf("idle decision: %+v", decision)
	}

	response.Blocks = append(response.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, ProviderItemID: "final", ProviderPhase: "final_answer", Text: "qualified answer"})
	result.FinalAssistantReport = &seam.AssistantReportReference{Kind: seam.AssistantReportProviderItems, ProviderItemIDs: []string{"final"}}
	writeResult()
	obs, err = resolve()
	if err != nil {
		t.Fatal(err)
	}
	delivery = shapeChildDelivery(obs)
	if delivery.Response == nil || len(delivery.Response.Blocks) != 1 || delivery.Response.Blocks[0].Text != "qualified answer" ||
		store.decideChildWake(obs, delivery.Transcript).Reason != wakeReasonFinalText {
		t.Fatalf("selected follow-up: %+v", delivery)
	}
	result.FinalAssistantReport.ProviderItemIDs = []string{"missing"}
	writeResult()
	if _, err = resolve(); err == nil {
		t.Fatal("broken canonical report was accepted")
	}
	result.FinalAssistantReport = nil
	result.ActualBinding = &seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeNativeAgent}
	writeResult()
	obs, err = resolve()
	if err != nil {
		t.Fatal(err)
	}
	if obs.FinalAssistantReport == nil || obs.FinalAssistantReport.Kind != seam.AssistantReportUnavailable || obs.FinalAssistantContent != nil {
		t.Fatalf("native result without reference fell back to commentary: %+v", obs)
	}
}

func TestChildDeliveryPreservesSelectedImagesAndTextBound(t *testing.T) {
	hash := strings.Repeat("a", 64)
	image := seam.ContentBlock{Type: seam.ContentBlockImage, URI: "gormlin-objects://sha256/aa/aa/" + hash, MediaType: "image/png", Size: 12}
	flat := seam.TextContent("flat commentary")
	obs := childObservation(seam.OutcomeCompleted, &flat)
	obs.FinalAssistantReport = &seam.AssistantReportReference{Kind: seam.AssistantReportWorkingTurn}
	obs.FinalAssistantContent = &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: strings.Repeat("x", childreport.MaxReportBytes)}, image,
		{Type: seam.ContentBlockText, Text: "must be truncated"}}}
	delivery := shapeChildDelivery(obs)
	if delivery.Response == nil || len(delivery.Response.Blocks) != 2 || delivery.Response.Blocks[1].URI != image.URI || !delivery.Transcript.FinalTextTruncated ||
		delivery.Transcript.DeliveredBytes != childreport.MaxReportBytes {
		t.Fatalf("bounded image report: %+v", delivery)
	}
	encoded, err := encodeChildDelivery(delivery)
	if err != nil {
		t.Fatal(err)
	}
	projected := childreport.CompactProviderView(encoded)
	if len(projected.Blocks) != 2 || projected.Blocks[1].URI != image.URI || strings.Contains(projected.Blocks[0].Text, "must be truncated") {
		t.Fatalf("parent projection: %+v", projected)
	}
	obs.FinalAssistantContent = &seam.Content{Blocks: []seam.ContentBlock{image}}
	delivery = shapeChildDelivery(obs)
	if delivery.Transcript.FinalText != "absent" || delivery.Response == nil || len(delivery.Response.Blocks) != 1 || delivery.Response.Blocks[0].URI != image.URI {
		t.Fatalf("image-only report: %+v", delivery)
	}
}
