package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childSettlementSink struct {
	store  *Store
	origin seam.OpaqueID
	events chan bool
}

func (sink *childSettlementSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs {
		return
	}
	if !childJobMu.TryLock() {
		sink.events <- false
		return
	}
	childJobMu.Unlock()
	job, err := sink.store.homes.Jobs.Read(string(sink.origin))
	sink.events <- err == nil && job.State == jobfiles.StateCancelled
}

func TestChildStopNotifiesAfterSettlementAndOuterScope(t *testing.T) {
	s, _, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	sink := &childSettlementSink{store: s, origin: origin, events: make(chan bool, 2)}
	s.homes.Jobs.SetStateChangeSink(sink)
	ctx, flush := StateNotificationScope(context.Background())
	stop, err := s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1})
	if err != nil || stop.Stop == nil {
		flush()
		t.Fatalf("stop: %+v %v", stop, err)
	}
	select {
	case <-sink.events:
		flush()
		t.Fatal("job change was delivered inside the outer scope")
	default:
	}
	flush()
	select {
	case ok := <-sink.events:
		if !ok {
			t.Fatal("sink observed held child lock or missing settled state")
		}
	default:
		t.Fatal("job settlement did not notify")
	}
}

type childCreationProjectionSink struct {
	state  *childState
	origin seam.OpaqueID
	events chan bool
}

func (sink *childCreationProjectionSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs {
		return
	}
	if !sink.state.mu.TryLock() {
		sink.events <- false
		return
	}
	_, ok := sink.state.origins[sink.origin]
	sink.state.mu.Unlock()
	sink.events <- ok
}

func TestChildCreationNotifiesAfterProjectionAndOuterScope(t *testing.T) {
	s, _, _ := rehomeFixture(t)
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	id := seam.NewOpaqueID()
	sink := &childCreationProjectionSink{state: st, origin: id, events: make(chan bool, 2)}
	s.homes.Jobs.SetStateChangeSink(sink)
	ctx, flush := StateNotificationScope(context.Background())
	if err = s.saveChildOriginContext(ctx, childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: id}}); err != nil {
		flush()
		t.Fatal(err)
	}
	select {
	case <-sink.events:
		flush()
		t.Fatal("job change was delivered before outer scope completed")
	default:
	}
	flush()
	select {
	case ok := <-sink.events:
		if !ok {
			t.Fatal("sink observed missing projection or held state mutex")
		}
	default:
		t.Fatal("child creation did not notify")
	}
}
