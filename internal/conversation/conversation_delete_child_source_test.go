package conversation

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Exercise the actual delete owner: a durable original decision must remain
// readable even when it has not yet been captured in the child job.
func TestDeleteConversationPreservesChildSourceDecision(t *testing.T) {
	ctx := context.Background()
	s, _, dispatch, send, accepted := workStopFixture(t)
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) { return nil, nil })
	accepted.State = seam.AcceptanceRejected
	accepted.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
	decision, _, err := dispatch.RecordWorkDecision(ctx, send, accepted, seam.OutcomeFailed)
	if err != nil || decision == nil {
		t.Fatalf("record original child decision: %+v %v", decision, err)
	}
	job, err := s.homes.Jobs.Read(string(dispatch.command.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateFailed
	if err = s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	target := dispatch.command.Target.ConversationID
	_, err = s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: target, By: "operator"})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "child_source_evidence_retained" {
		t.Fatalf("delete did not name retained child evidence: %v", err)
	}
	path, _, err := s.transcriptFiles.path(string(target))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("refused delete lost child source: %v", err)
	}
	unrelated, err := createRootWithTitleSource(ctx, "agent", "Unrelated", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: unrelated.ConversationID, By: "operator"}); err != nil {
		t.Fatalf("unrelated conversation delete was held: %v", err)
	}
}

// A decision arriving after the initial delete preflight must still be seen
// before the source is removed under the target lifecycle lease.
func TestDeleteConversationRechecksNewChildDecision(t *testing.T) {
	ctx := context.Background()
	s, _, dispatch, send, accepted := workStopFixture(t)
	job, err := s.homes.Jobs.Read(string(dispatch.command.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateFailed
	if err = s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) {
		once.Do(func() { close(entered); <-release })
		return nil, nil
	})
	done := make(chan error, 1)
	go func() {
		_, deleteErr := s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: dispatch.command.Target.ConversationID, By: "operator"})
		done <- deleteErr
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("delete preflight did not reach its barrier")
	}
	accepted.State = seam.AcceptanceRejected
	accepted.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
	_, _, err = dispatch.RecordWorkDecision(ctx, send, accepted, seam.OutcomeFailed)
	close(release)
	if err != nil {
		t.Fatalf("save decision while delete preflight was paused: %v", err)
	}
	select {
	case err = <-done:
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "child_source_evidence_retained" {
			t.Fatalf("delete missed new child decision: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delete remained blocked after release")
	}
}

func TestDeleteConversationAllowsChildWithoutWorkEvidence(t *testing.T) {
	s, _, dispatch, _, _ := workStopFixture(t)
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) { return nil, nil })
	job, err := s.homes.Jobs.Read(string(dispatch.command.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateDone
	if err = s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteConversation(context.Background(), seam.ConversationArchiveCommand{ConversationID: dispatch.command.Target.ConversationID, By: "operator"}); err != nil {
		t.Fatalf("child without retained work evidence was unnecessarily held: %v", err)
	}
}
