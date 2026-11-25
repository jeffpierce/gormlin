package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// slimRun is a long worker run: 60 tool calls with their results and a line of
// commentary between them, then the final answer.
func slimRun() seam.Content {
	var blocks []seam.ContentBlock
	for i := 0; i < 60; i++ {
		blocks = append(blocks,
			seam.ContentBlock{Type: seam.ContentBlockText, Text: fmt.Sprintf("step %d: %s", i, strings.Repeat("thinking ", 40))},
			seam.ContentBlock{Type: seam.ContentBlockToolUse, Text: strings.Repeat("c", 200)},
			seam.ContentBlock{Type: seam.ContentBlockToolResult, Text: strings.Repeat("r", 600)})
	}
	return seam.Content{Blocks: append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: "All done: the change is in."})}
}

type slimChild struct {
	restartChild
	run, brief seam.Content
}

// admitSlimChild admits a child whose brief is big and whose transcript holds
// the committed pair of its one operation: the brief and the long run.
func (p *restartProfile) admitSlimChild(t *testing.T, ctx context.Context, producer seam.WorkProducerIdentity, withTranscript bool) slimChild {
	t.Helper()
	brief := seam.TextContent(strings.Repeat("the brief of this task. ", 800))
	child := p.admitChild(t, ctx, producer, "long run", false)
	op, conv := string(child.accepted.OperationID), string(child.admission.Child.ConversationID)
	if err := p.s.updateChildJobBody(child.admission.WorkOriginID, func(rec *childOriginRecord) { rec.Command.Input = brief }); err != nil {
		t.Fatal(err)
	}
	run := slimRun()
	generation := int64(child.admission.Child.Generation) + 1
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: child.accepted.OperationID, Causal: seam.Causal{CommandID: child.command.CommandID}, CreatedAt: time.Now().UTC()},
		ConversationID: child.admission.Child.ConversationID, StandingAgentID: child.admission.Child.StandingAgentID, MessageID: child.accepted.MessageID, MessageGeneration: 1,
		ConversationHeadID: seam.OpaqueID("head-" + op), ConversationGeneration: int(generation),
		ReceiptID: child.accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &run}
	if !withTranscript {
		// A terminal-only observation: the result exists, the transcript never held the pair.
		result.ConversationHeadID, result.ConversationGeneration, generation = "", 0, int64(child.admission.Child.Generation)
	}
	raw, _ := json.Marshal(result)
	if withTranscript {
		for _, body := range []struct {
			role string
			c    seam.Content
		}{{"user", brief}, {"assistant", run}} {
			content, _ := encodeContent(&body.c)
			if _, _, err := p.s.transcriptFiles.AppendMessage(ctx, Message{MessageID: messageIDFor(body.role, child, op), ConversationID: conv, Content: content}, generation, body.role, op); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := p.s.transcriptFiles.AppendResult(ctx, conv, op, generation, raw, nil, nil); err != nil {
		t.Fatal(err)
	}
	return slimChild{restartChild: child, run: run, brief: brief}
}

func (p *restartProfile) childJobBody(t *testing.T, origin seam.OpaqueID) (jobfiles.Job, childOriginRecord) {
	t.Helper()
	job, _, err := p.h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	return job, rec
}

// A new result stores the final answer and a reference to the child's
// transcript, not the run; the run is read back through the transcript, and what
// the parent is sent is what it would have been with the whole run stored.
func TestNewChildResultKeepsItsRunInTheTranscript(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	out := &lockedBuffer{}
	p.log = slog.New(slog.NewTextHandler(out, nil))
	p.restart(t, false)
	c := p.admitSlimChild(t, ctx, p.producerIdentity(seam.DAGRunWorkProducerKind, "run"), true)
	p.restart(t, false) // the assignment is read back from its file, brief included
	p.capture(t, ctx, &c.restartChild)

	job, rec := p.childJobBody(t, c.admission.WorkOriginID)
	if len(rec.Results) != 1 || rec.Results[0].ResponseKept == nil {
		t.Fatalf("stored result is not a reference: %+v", rec.Results)
	}
	stored := rec.Results[0]
	if k := stored.ResponseKept; k.ConversationID != c.admission.Child.ConversationID || k.OperationID != c.accepted.OperationID || k.Blocks != 181 || k.ToolCalls != 60 || k.ToolResults != 60 {
		t.Fatalf("reference %+v", k)
	}
	full, _ := json.Marshal(seam.ChildResultObservation{Response: &c.run})
	resultBytes, _ := json.Marshal(stored)
	t.Logf("job body %d bytes; run alone is %d bytes; stored result %d bytes", len(job.Body), len(full), len(resultBytes))
	if len(resultBytes) > len(full)/10 {
		t.Fatalf("stored result is %d bytes for a %d byte run", len(resultBytes), len(full))
	}
	if stored.Response == nil || len(stored.Response.Blocks) != 1 || stored.Response.Blocks[0].Text != "All done: the change is in." {
		t.Fatalf("what the result still holds: %+v", stored.Response)
	}
	if lines := logLines(out, 0, "conversation.child.result_run_in_transcript"); len(lines) != 1 {
		t.Fatalf("slim receipt lines: %q", lines)
	}

	// The whole run comes back through the transcript when asked for.
	got, err := p.s.ReadChildResultObservation(ctx, seam.ChildResultObservationRequest{ResultID: stored.ResultID, IncludeRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Response, &c.run) {
		t.Fatalf("run read back has %d blocks, want %d", len(got.Response.Blocks), len(c.run.Blocks))
	}
	short, err := p.s.ReadChildResultObservation(ctx, seam.ChildResultObservationRequest{ResultID: stored.ResultID})
	if err != nil || short.Response == nil || len(short.Response.Blocks) != 1 {
		t.Fatalf("read without the run: %+v %v", short.Response, err)
	}

	// The parent-visible delivery is the one the whole run produces.
	whole := stored
	whole.Response, whole.ResponseKept = &c.run, nil
	if a, b := shapeChildDelivery(stored), shapeChildDelivery(whole); !reflect.DeepEqual(a, b) {
		t.Fatalf("delivery differs:\n kept  %+v\n whole %+v", a.Transcript, b.Transcript)
	}

	// A transcript that no longer holds the run: the reader gets the final answer and is told.
	gone := stored
	gone.ResponseKept = &seam.ChildResponseKept{ConversationID: "no-such-conversation", OperationID: stored.ResponseKept.OperationID}
	noted := p.s.withChildRun(ctx, gone)
	last := noted.Response.Blocks[len(noted.Response.Blocks)-1].Text
	if last != childRunGoneNote || noted.Response.Blocks[0].Text != "All done: the change is in." {
		t.Fatalf("run gone: %+v", noted.Response.Blocks)
	}
}

// A result captured before results were stored small is cut by the background
// pass, and the delivery the parent gets from it does not change; the brief is
// replaced by a stub an owner still holding the whole command recognises.
func TestSlimPassCutsAFinishedChildAndLeavesItsDelivery(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	out := &lockedBuffer{}
	p.log = slog.New(slog.NewTextHandler(out, nil))
	p.restart(t, false)
	producer := p.producerIdentity(seam.DAGRunWorkProducerKind, "run")
	c := p.admitSlimChild(t, ctx, producer, true)
	noTranscript := p.admitSlimChild(t, ctx, producer, false)
	p.restart(t, false)
	p.deliver(t, ctx, &c.restartChild)
	p.deliver(t, ctx, &noTranscript.restartChild)

	// Make c a legacy child: its file holds the whole run and the whole brief.
	var original seam.ChildResultObservation
	if err := p.s.updateChildJobBody(c.admission.WorkOriginID, func(rec *childOriginRecord) {
		rec.Results[0].Response, rec.Results[0].ResponseKept = &c.run, nil
		original = rec.Results[0]
	}); err != nil {
		t.Fatal(err)
	}
	st, _ := p.s.children()
	st.mu.Lock()
	st.results[original.ResultID] = original
	st.mu.Unlock()
	wantDelivery := shapeChildDelivery(original)
	before, _ := p.childJobBody(t, c.admission.WorkOriginID)

	pass, err := p.s.SlimChildEnvelopes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("pass: %+v", pass)
	if pass.Jobs != 1 || pass.Results != 1 || pass.Briefs != 1 || pass.BytesAfter >= pass.BytesBefore/5 {
		t.Fatalf("pass: %+v", pass)
	}
	after, rec := p.childJobBody(t, c.admission.WorkOriginID)
	t.Logf("job body %d -> %d bytes (pass counted %d -> %d)", len(before.Body), len(after.Body), pass.BytesBefore, pass.BytesAfter)
	if rec.InputKept == nil || rec.InputKept.SHA256 == "" || rec.Results[0].ResponseKept == nil {
		t.Fatalf("not cut: %+v", rec.InputKept)
	}
	if got := shapeChildDelivery(rec.Results[0]); !reflect.DeepEqual(got, wantDelivery) {
		t.Fatalf("delivery changed by the cut")
	}
	whole := jobCommand(t, before).Command
	if !childCommandsMatch(whole, nil, rec.Command, rec.InputKept) || !sameChildCommand(childOriginRecord{Command: whole}, rec) {
		t.Fatal("the owner's whole command no longer matches its slimmed assignment")
	}
	whole.Title = "another"
	if childCommandsMatch(whole, nil, rec.Command, rec.InputKept) {
		t.Fatal("a different command matched")
	}
	if memory := st.origins[c.admission.WorkOriginID]; memory.InputKept == nil || st.results[original.ResultID].ResponseKept == nil {
		t.Fatal("in-process books were not brought to the file")
	}

	// The child whose transcript does not hold its run is left whole, with the reason.
	_, whole2 := p.childJobBody(t, noTranscript.admission.WorkOriginID)
	if whole2.InputKept != nil || whole2.Results[0].ResponseKept != nil && !bytes.Contains([]byte(fmt.Sprint(whole2.Results[0].Response)), []byte("All done")) {
		t.Fatalf("child without a transcript was cut: %+v", whole2.InputKept)
	}
	if pass.Skipped[slimSkipRunNotKept] != 1 {
		t.Fatalf("skipped: %+v", pass.Skipped)
	}
	if lines := logLines(out, 0, "child results slimmed"); len(lines) != 1 || !strings.Contains(lines[0], "jobs=1") {
		t.Fatalf("pass receipt: %q", lines)
	}

	// A running child is never touched.
	run := p.admitSlimChild(t, ctx, producer, true)
	runStarted, _ := p.childJobBody(t, run.admission.WorkOriginID)
	if cut, err := p.s.slimChildEnvelope(ctx, p.s.transcriptFiles.detachedView(), st, run.admission.WorkOriginID); err != nil || cut.Skip != slimSkipNotFinished {
		t.Fatalf("running child: %+v %v", cut, err)
	}
	if again, _ := p.childJobBody(t, run.admission.WorkOriginID); !bytes.Equal(again.Body, runStarted.Body) {
		t.Fatal("a running child's file changed")
	}

	// A pass that changes nothing still leaves its receipt, so a quiet log means the pass did not run.
	if _, err = p.s.SlimChildEnvelopes(ctx); err != nil {
		t.Fatal(err)
	}
	if lines := logLines(out, 0, "child results slimmed"); len(lines) != 2 || !strings.Contains(lines[1], "changed=false") || !strings.Contains(lines[1], "candidates=") {
		t.Fatalf("receipt of a pass that changed nothing: %q", lines)
	}
}

func jobCommand(t *testing.T, j jobfiles.Job) childOriginRecord {
	t.Helper()
	var rec childOriginRecord
	if err := json.Unmarshal(j.Body, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func messageIDFor(role string, c restartChild, op string) string {
	if role == "user" {
		return string(c.accepted.MessageID)
	}
	return "assistant-" + op
}
