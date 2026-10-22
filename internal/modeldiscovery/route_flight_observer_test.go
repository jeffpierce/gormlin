package modeldiscovery

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeWaitHandler struct{ waiting chan struct{} }

type routeRefreshResult struct {
	observation RouteObservation
	err         error
}

func (h *routeWaitHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *routeWaitHandler) Handle(_ context.Context, record slog.Record) error {
	if record.Message != "route model discovery waiting" {
		return nil
	}
	same := false
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "same_observation" {
			same = attr.Value.Bool()
		}
		return true
	})
	if same {
		select {
		case h.waiting <- struct{}{}:
		default:
		}
	}
	return nil
}
func (h *routeWaitHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *routeWaitHandler) WithGroup(string) slog.Handler      { return h }

func TestRefreshRouteJoinsExactFlightAndKeepsLastSuccessOnFailure(t *testing.T) {
	ctx := context.Background()
	db := routeTestLedger(t, filepath.Join(t.TempDir(), "route-flight.db"))
	defer db.Close()
	installRouteTables(t, db)

	var calls atomic.Int32
	secondStarted := make(chan struct{})
	var secondStartOnce sync.Once
	secondCancelled := make(chan struct{}, 1)
	releaseFailure := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFailure) }) }
	runtime := activeRouteRuntime(t, func(callCtx context.Context, _ seam.CredentialHandle) (seam.ProviderModelList, error) {
		if calls.Add(1) == 1 {
			return seam.ProviderModelList{Models: []seam.ProviderModel{}}, nil
		}
		secondStartOnce.Do(func() { close(secondStarted) })
		select {
		case <-callCtx.Done():
			select {
			case secondCancelled <- struct{}{}:
			default:
			}
			return seam.ProviderModelList{}, callCtx.Err()
		case <-releaseFailure:
			return seam.ProviderModelList{}, errors.New("provider unavailable")
		}
	})
	defer runtime.Close()
	defer release()

	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type",
		RouteGeneration: 3, CredentialReference: "credential"}
	handler := &routeWaitHandler{waiting: make(chan struct{}, 4)}
	a := New(db, runtime, slog.New(handler))
	first, err := a.RefreshRoute(ctx, 7, route)
	if err != nil || first.Outcome != Success {
		t.Fatalf("initial inventory: %+v, %v", first, err)
	}

	ownerDone := make(chan routeRefreshResult, 1)
	go func() {
		observation, err := a.RefreshRoute(ctx, 7, route)
		ownerDone <- routeRefreshResult{observation: observation, err: err}
	}()
	select {
	case <-secondStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("second provider call did not start")
	}

	during, err := a.ReadRoute(ctx, 7, route)
	if err != nil || !during.Current || during.Stale || !during.Refreshing || during.LatestAttempt == nil || during.LatestAttempt.FinishedAt != nil ||
		during.LastSuccess == nil || during.LastSuccess.ID != first.ID {
		t.Fatalf("active refresh did not retain qualified prior success: %+v, %v", during, err)
	}
	secondID := during.LatestAttempt.ID

	waiterCtx, cancelWaiter := context.WithCancel(ctx)
	cancelledWaiterDone := make(chan error, 1)
	go func() {
		_, err := a.RefreshRoute(waiterCtx, 7, route)
		cancelledWaiterDone <- err
	}()
	awaitSignal(t, handler.waiting, "cancelable waiter did not join the exact flight")
	cancelWaiter()
	select {
	case err := <-cancelledWaiterDone:
		if err == nil {
			t.Fatal("canceled waiter unexpectedly succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled waiter did not return")
	}
	select {
	case <-secondCancelled:
		t.Fatal("canceling a waiter canceled the owner's provider request")
	default:
	}
	select {
	case <-ownerDone:
		t.Fatal("owner completed before the test released its provider call")
	default:
	}

	joinedDone := make(chan routeRefreshResult, 1)
	go func() {
		observation, err := a.RefreshRoute(ctx, 7, route)
		joinedDone <- routeRefreshResult{observation: observation, err: err}
	}()
	awaitSignal(t, handler.waiting, "second waiter did not join the exact flight")
	release()
	owner := awaitResult(t, ownerDone, "owner refresh")
	joined := awaitResult(t, joinedDone, "joined refresh")
	if owner.err == nil || joined.err == nil || owner.observation.Outcome != Failed || joined.observation.Outcome != Failed ||
		owner.observation.ID != secondID || joined.observation.ID != secondID {
		t.Fatalf("joined callers did not share the failed observation: owner=%+v/%v joined=%+v/%v",
			owner.observation, owner.err, joined.observation, joined.err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected one call per flight (initial success plus shared failure), got %d", got)
	}
	after, err := a.ReadRoute(ctx, 7, route)
	if err != nil || !after.Current || !after.Stale || after.Refreshing || after.LatestAttempt == nil ||
		after.LatestAttempt.ID != secondID || after.LatestAttempt.Outcome != Failed ||
		after.LastSuccess == nil || after.LastSuccess.ID != first.ID {
		t.Fatalf("failed latest observation did not preserve prior success as stale: %+v, %v", after, err)
	}
}

func awaitSignal(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal(message)
	}
}

func awaitResult(t *testing.T, result <-chan routeRefreshResult, label string) routeRefreshResult {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not complete", label)
		return routeRefreshResult{}
	}
}
