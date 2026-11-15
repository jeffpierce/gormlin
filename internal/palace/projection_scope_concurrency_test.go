package palace

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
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

func (s *gatedProjectionSource) CitationCatalogFootprint(ctx context.Context) (int, int, error) {
	bounded, ok := s.ProjectionSource.(interface {
		CitationCatalogFootprint(context.Context) (int, int, error)
	})
	if !ok {
		return 0, 0, projectionUnavailable("Bounded Palace catalog names are unavailable for citations.", CauseProjectionUnavailable)
	}
	return bounded.CitationCatalogFootprint(ctx)
}

func (s *gatedProjectionSource) CitationCatalogNamesBounded(ctx context.Context, maxEntries, maxBytes int) ([]string, error) {
	bounded, ok := s.ProjectionSource.(interface {
		CitationCatalogNamesBounded(context.Context, int, int) ([]string, error)
	})
	if !ok {
		return nil, projectionUnavailable("Bounded Palace catalog names are unavailable for citations.", CauseProjectionUnavailable)
	}
	return bounded.CitationCatalogNamesBounded(ctx, maxEntries, maxBytes)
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
	wide, err := p.ensureCurrent(ctx, []string{"vault"})
	if err != nil {
		t.Fatal(err)
	}
	defer wide.release()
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
	defer narrow.release()
	if !sameScope(narrow.scope, []string{"prime"}) || !sameScope(wide.scope, []string{"vault"}) {
		t.Fatalf("citation scopes crossed requests: narrow=%v wide=%v", narrow.scope, wide.scope)
	}
}

// A blocked first scope must not let a concurrent overlapping query finish;
// cancellation exits that query and a later query can still recover.
func TestCitationOverlappingScopeCancellationAndRecovery(t *testing.T) {
	ctx, store, _ := crosslinkReadFixture(t)
	source := &gatedProjectionSource{ProjectionSource: store, entered: make(chan struct{}), resume: make(chan struct{})}
	service := NewCitationsService(source, slog.Default())
	first := make(chan error, 1)
	go func() {
		_, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: []string{"prime"}})
		first <- err
	}()
	select {
	case <-source.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first citation build did not pause")
	}
	waitCtx, cancel := context.WithCancel(ctx)
	started, result := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, err := service.QueryCitations(waitCtx, seam.PalaceCitationsQuery{Action: "stats", Databases: []string{"prime", "vault"}})
		result <- err
	}()
	<-started
	select {
	case err := <-result:
		close(source.resume)
		t.Fatalf("overlapping read returned before release: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			close(source.resume)
			t.Fatalf("cancelled read = %v", err)
		}
	case <-time.After(5 * time.Second):
		close(source.resume)
		t.Fatal("cancelled read did not return")
	}
	close(source.resume)
	select {
	case err := <-first:
		if err != nil {
			t.Fatalf("first read failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first read did not resume")
	}
	recovered, err := service.QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "stats", Databases: []string{"prime", "vault"}})
	if err != nil || !sameScope(recovered.Scope, []string{"prime", "vault"}) {
		t.Fatalf("recovery reply=%+v err=%v", recovered, err)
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
