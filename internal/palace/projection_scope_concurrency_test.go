package palace

import (
	"context"
	"log/slog"
	"testing"
	"time"
)

// gatedProjectionSource pauses the first request after its real Store view has
// been consumed and its projection published, but before ensureCurrent returns.
type gatedProjectionSource struct {
	ProjectionSource
	entered chan struct{}
	resume  chan struct{}
}

func (s *gatedProjectionSource) AcquireViews(ctx context.Context, names []string) (ViewSet, error) {
	views, err := s.ProjectionSource.AcquireViews(ctx, names)
	if err != nil {
		return nil, err
	}
	if len(names) == 1 && names[0] == "prime" {
		return gatedViewSet{ViewSet: views, entered: s.entered, resume: s.resume}, nil
	}
	return views, nil
}

type gatedViewSet struct {
	ViewSet
	entered chan struct{}
	resume  chan struct{}
}

func (v gatedViewSet) Release() { v.ViewSet.Release(); close(v.entered); <-v.resume }

func TestCitationRequestKeepsItsOwnScopeAcrossConcurrentPublish(t *testing.T) {
	ctx, store, _ := crosslinkReadFixture(t)
	source := &gatedProjectionSource{ProjectionSource: store, entered: make(chan struct{}), resume: make(chan struct{})}
	p := newCitationProjection(source, slog.Default())
	first := make(chan citationRequestView, 1)
	firstErr := make(chan error, 1)
	go func() { v, err := p.ensureCurrent(ctx, []string{"prime"}); first <- v; firstErr <- err }()
	select {
	case <-source.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("narrow citation build did not pause")
	}
	wide, err := p.ensureCurrent(ctx, []string{"prime", "vault"})
	if err != nil {
		t.Fatal(err)
	}
	close(source.resume)
	select {
	case err := <-firstErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("narrow citation request did not resume")
	}
	narrow := <-first
	if !sameScope(narrow.scope, []string{"prime"}) || !sameScope(wide.scope, []string{"prime", "vault"}) {
		t.Fatalf("citation scopes crossed requests: narrow=%v wide=%v", narrow.scope, wide.scope)
	}
}

func TestCrosslinkRequestKeepsItsOwnScopeAcrossConcurrentPublish(t *testing.T) {
	ctx, store, _ := crosslinkReadFixture(t)
	source := &gatedProjectionSource{ProjectionSource: store, entered: make(chan struct{}), resume: make(chan struct{})}
	p := newCrosslinkFollowProjection(source, store, slog.Default())
	first := make(chan crosslinkRequestView, 1)
	firstErr := make(chan error, 1)
	go func() { v, err := p.ensureCurrent(ctx, []string{"prime"}); first <- v; firstErr <- err }()
	select {
	case <-source.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("narrow crosslink build did not pause")
	}
	wide, err := p.ensureCurrent(ctx, []string{"prime", "vault"})
	if err != nil {
		t.Fatal(err)
	}
	close(source.resume)
	select {
	case err := <-firstErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("narrow crosslink request did not resume")
	}
	narrow := <-first
	if !sameScope(narrow.scope, []string{"prime"}) || !sameScope(wide.scope, []string{"prime", "vault"}) {
		t.Fatalf("crosslink scopes crossed requests: narrow=%v wide=%v", narrow.scope, wide.scope)
	}
}
