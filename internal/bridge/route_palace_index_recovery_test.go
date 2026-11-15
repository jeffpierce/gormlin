package bridge

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeIndexRecovery struct {
	reads   chan seam.PalaceIndexRecoveryQuery
	replays chan seam.PalaceIndexRecordedReplay
}

func (f *fakeIndexRecovery) ReadRecordedIndexCommands(_ context.Context, q seam.PalaceIndexRecoveryQuery) (seam.PalaceIndexRecoveryPage, error) {
	f.reads <- q
	return seam.PalaceIndexRecoveryPage{Database: q.Database, RunID: q.RunID, SnapshotToken: "snapshot", Records: []seam.PalaceIndexRecordedCommand{}}, nil
}

func (f *fakeIndexRecovery) ReplayRecordedIndexCommand(_ context.Context, q seam.PalaceIndexRecordedReplay) (seam.PalaceIndexRun, error) {
	f.replays <- q
	return seam.PalaceIndexRun{Database: q.Database, RunID: q.RunID}, nil
}

func TestPalaceIndexRecoveryRoutes(t *testing.T) {
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	deny := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network denied in index recovery fixture")
	}}
	http.DefaultTransport, http.DefaultClient = deny, &http.Client{Transport: deny}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	fake := &fakeIndexRecovery{reads: make(chan seam.PalaceIndexRecoveryQuery, 1), replays: make(chan seam.PalaceIndexRecordedReplay, 1)}
	page := &fakePageChannel{}
	lanes := NewLanes(nil)
	t.Cleanup(func() { _ = lanes.Close(context.Background()) })
	Attach(page, Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "operator", PrincipalID: "operator", HostID: "fixture"}, Lanes: lanes, PalaceIndexRecovery: fake})
	page.invoke(string(KindQuery), rawEnvelope(t, SchemaPalaceIndexRecovery, "read", map[string]any{"database": "prime", "run_id": "run"}))
	select {
	case q := <-fake.reads:
		if q.Database != "prime" || q.RunID != "run" {
			t.Fatalf("query: %+v", q)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("recorded-command query was not routed")
	}
	page.invoke(string(KindCommand), rawEnvelope(t, SchemaPalaceIndexReplayRecorded, "replay", map[string]any{"database": "prime", "run_id": "run", "record": map[string]any{"run_id": "run", "control": map[string]any{"database": "prime", "run_id": "run", "command_id": "saved", "action": "stop", "expected_attempt": 1}, "applied_attempt": 2}}))
	select {
	case q := <-fake.replays:
		if q.Record.Control == nil || q.Record.Control.CommandID != "saved" || q.Record.AppliedAttempt != 2 {
			t.Fatalf("replay: %+v", q)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replay-only command was not routed")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		posts := page.snapshot()
		if len(posts) >= 2 {
			seen := map[string]string{}
			for _, post := range posts {
				if out, ok := post.payload.(outboundPayload); ok {
					seen[out.CorrelationID] = out.SchemaVersion
				}
			}
			if seen["read"] != SchemaPalaceIndexRecovery || seen["replay"] != SchemaPalaceIndexReplayRecorded {
				t.Fatalf("incorrect correlated replies: %+v", seen)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("recorded-command replies were not posted")
}
