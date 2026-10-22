package providerhost

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAccountListingGuardCoalescesRetainsAndAllowsForcedRefresh(t *testing.T) {
	command := accountCommand(t, graph(providerconfig.RouteTypeOpenAIAPIHTTP, "https://api.openai.com"))
	command.accountListings.minimumAge = time.Minute
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	WithAccountCredentialLister(func(context.Context, SourceModelsAccountRoute) ([]seam.ProviderModel, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return []seam.ProviderModel{{ID: "gpt-6"}}, nil
	})(command)

	first := make(chan seam.SourceModelsReply, 1)
	go func() {
		reply, _ := command.List(context.Background(), accountRequestWithID("acct-1", "first"))
		first <- reply
	}()
	<-started

	second := make(chan seam.SourceModelsReply, 1)
	go func() {
		reply, _ := command.List(context.Background(), accountRequestWithID("acct-1", "second"))
		second <- reply
	}()
	waitForAccountListingWaiter(t, command)
	close(release)
	firstReply, secondReply := <-first, <-second
	if calls.Load() != 1 {
		t.Fatalf("concurrent account requests called the lister %d times, want 1", calls.Load())
	}
	if !firstReply.InventoryObserved || !secondReply.InventoryObserved || secondReply.ServedFrom != "coalesced" {
		t.Fatalf("in-flight request was not shared: first=%+v second=%+v", firstReply, secondReply)
	}

	retained, err := command.List(context.Background(), accountRequestWithID("acct-1", "retained"))
	if err != nil || retained.ServedFrom != "retained" || retained.Age == "" || calls.Load() != 1 {
		t.Fatalf("repeat request did not reuse the inventory: reply=%+v err=%v calls=%d", retained, err, calls.Load())
	}
	forced := accountRequestWithID("acct-1", "forced")
	forced.Force = true
	refreshed, err := command.List(context.Background(), forced)
	if err != nil || !refreshed.InventoryObserved || refreshed.ServedFrom != "" || calls.Load() != 2 {
		t.Fatalf("forced request did not list again: reply=%+v err=%v calls=%d", refreshed, err, calls.Load())
	}
}

func accountRequestWithID(accountID, commandID string) seam.SourceModelsRequest {
	return seam.SourceModelsRequest{PrincipalID: "p1", CommandID: seam.OpaqueID(commandID), AccountID: accountID}
}

func waitForAccountListingWaiter(t *testing.T, command *SourceModelsCommand) {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		command.accountListings.mu.Lock()
		joined := false
		for _, flight := range command.accountListings.inFlight {
			joined = flight.waiters > 0
		}
		command.accountListings.mu.Unlock()
		if joined {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("the second request did not join the in-flight listing")
		}
	}
}
