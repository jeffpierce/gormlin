package conversation

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func childStopPlacementFixture(t *testing.T, validate func(context.Context, seam.WorkProducerIdentity, int64) error) (*Store, *joblifecycle.Service, *WorkProducer, seam.OpaqueID) {
	t.Helper()
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent", HeadID: "parent-head", Generation: 1}
	child := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "child", HeadID: "child-head", Generation: 1}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.NewOpaqueID()
	a := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: origin, CommandID: "create", OperationID: "create-op", ReceiptID: "create-receipt", Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, CreatedAt: time.Now().UTC()}
	if err = s.saveChildOrigin(childOriginRecord{Admission: a}); err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateDone // a quiet assignment remains controllable
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	producer, err := s.NewWorkProducer(ctx, identity, validate)
	if err != nil {
		t.Fatal(err)
	}
	svc := joblifecycle.New(h.Jobs, nil)
	if err = svc.Register(ChildJobKind, s); err != nil {
		t.Fatal(err)
	}
	return s, svc, producer, origin
}

func TestChildStopSettlementFailureRetainsReceiptAndRetries(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s, _, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error {
		close(entered)
		<-release
		return nil
	})
	type result struct {
		reply seam.ChildStopReply
		err   error
	}
	done := make(chan result, 1)
	command := seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1}
	go func() {
		reply, err := s.StopUnadmittedChild(context.Background(), producer, command)
		done <- result{reply, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not reach the owner barrier")
	}
	path, err := s.homes.Files.Path(filepath.Join(jobfiles.KindFolder(childJobKind), string(origin)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	backup := path + ".fixture-backup"
	if err = os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	close(release)
	got := <-done
	if got.err == nil || got.reply.Disposition != "" || !strings.Contains(got.err.Error(), "settlement could not be verified") {
		t.Fatalf("unverified settlement reported success: %+v %v", got.reply, got.err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	saved, found := st.stops[origin]
	st.mu.Unlock()
	if !found || saved.StopID == "" {
		t.Fatal("first process-local Stop receipt was lost")
	}
	if err = os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	replayed, err := s.StopUnadmittedChild(context.Background(), producer, command)
	if err != nil || replayed.Stop == nil || replayed.Stop.StopID != saved.StopID || replayed.Stop.ReceiptID != saved.ReceiptID {
		t.Fatalf("retry failed to settle the same receipt: %+v %v", replayed, err)
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || archived || job.State != jobfiles.StateCancelled {
		t.Fatalf("retry did not settle assignment: %+v %v %v", job, archived, err)
	}
}

func TestChildStopAndArchiveSharePlacementOwner(t *testing.T) {
	for _, api := range []string{"unadmitted", "work", "origin"} {
		t.Run(api, func(t *testing.T) { testChildStopAndArchive(t, api) })
	}
}

func testChildStopAndArchive(t *testing.T, api string) {
	entered, release := make(chan struct{}), make(chan struct{})
	s, svc, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error {
		close(entered)
		<-release
		return nil
	})
	type result struct {
		disposition string
		err         error
	}
	done := make(chan result, 1)
	go func() {
		command := seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1}
		if api == "unadmitted" {
			reply, err := s.StopUnadmittedChild(context.Background(), producer, command)
			done <- result{reply.Disposition, err}
			return
		}
		if api == "work" {
			reply, err := s.StopChildWork(context.Background(), producer, command)
			done <- result{reply.Disposition, err}
			return
		}
		reply, err := s.StopChildWorkForOrigin(context.Background(), producer, "stop", origin)
		done <- result{reply.Disposition, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not reach the owner barrier")
	}
	if err := svc.Archive(string(origin), "fixture"); err == nil || !strings.Contains(err.Error(), "owner work") {
		t.Fatalf("archive did not report the in-progress Stop: %v", err)
	}
	close(release)
	got := <-done
	if got.err != nil || got.disposition != "stopped" {
		t.Fatalf("Stop did not settle: %s %v", got.disposition, got.err)
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || archived || job.State != jobfiles.StateCancelled {
		t.Fatalf("Stop did not settle the active assignment: %+v %v %v", job, archived, err)
	}
	if err = svc.Archive(string(origin), "fixture"); err != nil {
		t.Fatalf("archive retry after Stop: %v", err)
	}
	job, archived, err = s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || !archived || job.State != jobfiles.StateCancelled {
		t.Fatalf("archive lost settled assignment: %+v %v %v", job, archived, err)
	}
}

func TestArchiveWinningBeforeChildStopRefusesNewStop(t *testing.T) {
	s, svc, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err := svc.Archive(string(origin), "fixture"); err != nil {
		t.Fatal(err)
	}
	reply, err := s.StopUnadmittedChild(context.Background(), producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1})
	if err == nil || reply.Disposition != "" {
		t.Fatalf("archived assignment accepted new Stop: %+v %v", reply, err)
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || !archived || job.State != jobfiles.StateDone {
		t.Fatalf("archived assignment changed: %+v %v %v", job, archived, err)
	}
}
