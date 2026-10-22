package providerhost

// The one host-conditional witness for the codex arm: it spawns the REAL
// `codex app-server` this machine has, completes the real handshake, calls the
// real model/list, and asserts the catalog it returned. It skips on a host where
// the recorded or known-location search resolves nothing, so it is a witness
// where a Codex exists and silence where one does not.
//
// It prints ids and display names only. No other field, no environment value,
// and nothing from ~/.codex reaches the output.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestCodexAppServerListsModelsOnThisHost(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))
	lister := &codexAppServerLister{resources: nil, log: log}
	executable, ok := lister.executable(context.Background(), "host-witness")
	if !ok {
		t.Skip("no Codex executable resolves on this host; the codex arm has nothing to witness here")
	}
	t.Logf("codex executable: %s", executable)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	started := time.Now()
	listing, err := lister.list(ctx, "host-witness")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("real model/list failed after %v: %v", elapsed, err)
	}
	if len(listing.Models) == 0 {
		t.Fatalf("the real model/list returned no models (pages=%d)", listing.Pages)
	}
	rows := codexModelRows(listing.Models)
	if len(rows) == 0 {
		t.Fatalf("every listed model was dropped by the mapping")
	}
	t.Logf("model/list: pages=%d listed=%d rows=%d duration=%v", listing.Pages, len(listing.Models), len(rows), elapsed)
	for i, row := range rows {
		t.Logf("  %d. id=%s display=%s", i+1, row.ID, row.DisplayName)
	}
	for i, row := range rows {
		if row.ID == "" {
			t.Fatalf("row %d carried no id", i)
		}
	}

	// The wire the page actually receives, from the whole command rather than the
	// arm alone. seam.SourceModelsReply carries ids and display names and nothing
	// else, so printing it leaks nothing the rows above did not already show.
	command := NewSourceModels("p1", nil, nil, log, WithCodexAppServer(nil))
	reply, err := command.List(ctx, codexRequest())
	if err != nil {
		t.Fatalf("SourceModels.List: %v", err)
	}
	if !reply.InventoryObserved || reply.CauseType != "" || len(reply.Models) == 0 {
		t.Fatalf("the command did not publish the observed catalog: %+v", reply)
	}
	wire, err := json.Marshal(reply)
	if err != nil {
		t.Fatalf("marshalling the reply: %v", err)
	}
	t.Logf("gormlin.source-models.v1 reply: %s", wire)
}
