package dag

import (
	"context"
	"testing"
	"time"
)

func TestCancelActionServiceOwnerRequalification(t *testing.T) {
	s, peer, producer, id := cancelActionFixture(t)
	ctx := context.Background()
	w := CancelWork{RunID: "run", TaskID: "task", AttemptID: "attempt", WorkOriginID: "origin", CommandID: "service-owner"}
	a, err := s.BeginCancelAction(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	original, other := NewCancelActionProducerOwner(), NewCancelActionProducerOwner()
	if err = a.BindProducer(producer, id, original); err != nil {
		t.Fatal(err)
	}
	if err = a.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	claimed, err := peer.BeginCancelAction(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	defer claimed.ReleaseClaim()
	if ok, err := claimed.OwnedBy(other); err != nil || ok {
		t.Fatalf("peer service adopted producer: %v %v", ok, err)
	}
	if ok, err := claimed.OwnedBy(original); err != nil || !ok {
		t.Fatalf("original service lost identity: %v %v", ok, err)
	}
	checked, closed := make(chan struct{}), make(chan struct{})
	go func() { <-checked; original.Close(); close(closed) }()
	close(checked)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("service close blocked")
	}
	if err = claimed.BeginStop(); err == nil {
		t.Fatal("Stop entered after owner closed")
	}
	if ok, err := claimed.OwnedBy(original); err != nil || ok {
		t.Fatalf("closed service still authorized: %v %v", ok, err)
	}
	if report, err := claimed.ReportUnconfirmed(CancelActionReady); err != nil || !report {
		t.Fatalf("owner mismatch report: %v %v", report, err)
	}
	if err = claimed.FinishNoEffect(); err != nil {
		t.Fatal(err)
	}
}
