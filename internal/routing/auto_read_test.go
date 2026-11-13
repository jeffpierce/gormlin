package routing

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unlistedInventory is an account route whose first listing has not landed:
// joining it would hold the caller for the provider's whole listing.
type unlistedInventory struct{ joined chan struct{} }

func (unlistedInventory) AutoRoute(_ context.Context, choice seam.RouteModelIntent) (AutoRoute, error) {
	return AutoRoute{Route: choice, Cause: "model_listing_in_progress"}, nil
}

func (u unlistedInventory) ListRoute(_ context.Context, choice seam.RouteModelIntent) (AutoRoute, error) {
	u.joined <- struct{}{}
	return AutoRoute{Route: choice, Cause: "model_listing_failed:test"}, nil
}

// The Chat menu's Auto row and the context meter are page reads on the drainer
// every page read shares: they answer from the list the host holds and never
// join a listing. Only a send waits for it.
func TestPageReadsOfAutoNeverJoinTheRouteListing(t *testing.T) {
	inventory := unlistedInventory{joined: make(chan struct{}, 1)}
	pools := NewPools(newTestStore(t), NewAutoSource(inventory, nil, nil), nil)
	choice := seam.RouteModelIntent{PoolID: seam.AutoPoolID, AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-X",
		CredentialReference: "cred", BillingLaneID: "payer", ExecutionMode: seam.ExecutionModeOrdinary}
	view, err := pools.Auto(context.Background(), choice)
	if err != nil || view.Cause != AutoCauseNotListed {
		t.Fatalf("Auto = %+v, %v; want %s", view, err, AutoCauseNotListed)
	}
	if _, _, err := pools.Members(context.Background(), choice); err == nil {
		t.Fatal("Members of an unlisted Auto resolved")
	}
	select {
	case <-inventory.joined:
		t.Fatal("a page read joined the route listing")
	default:
	}
	if _, err := pools.Resolve(context.Background(), choice); err == nil {
		t.Fatal("a send resolved an Auto whose listing failed")
	}
	select {
	case <-inventory.joined:
	default:
		t.Fatal("a send did not wait for the route listing")
	}
}
