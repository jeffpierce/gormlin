package conversation

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The pending assignment owns a real retained job. Damage is confined to the
// temporary fixture and is kept until after the roster has reported it.
func TestWorkerRosterScopesPendingRetainedDamage(t *testing.T) {
	for _, scenario := range []string{"unreadable", "missing", "unrelated", "duplicate", "bad_envelope"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			owners := []seam.WorkProducerIdentity{rosterOwner("p", "a", "parent-a"), rosterOwner("p", "b", "parent-b")}
			s, h := rosterPrincipalFixture(t, owners)
			if _, err := s.children(); err != nil {
				t.Fatal(err)
			}
			root, err := s.childCapturePendingRoot()
			if err != nil {
				t.Fatal(err)
			}
			id := rosterFixtureID(t, 0)
			job, err := h.Jobs.Read(string(id))
			if err != nil {
				t.Fatal(err)
			}
			_, cmd, obs, _, _ := pendingCaptureFixture("damage")
			cmd.ChildWorkOriginID, obs.ChildWorkOriginID, obs.Producer = id, id, owners[0]
			lease, err := reservePendingChildCapture(root, owners[0], cmd, obs, job, job, true)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.release()
			path, err := h.Files.Path("jobs/child/" + string(id) + ".json")
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "unreadable":
				err = os.WriteFile(path, []byte("{broken"), 0600)
			case "missing":
				err = os.Remove(path)
			case "unrelated":
				err = os.WriteFile(filepath.Join(filepath.Dir(path), "unrelated.json"), []byte("{broken"), 0600)
			case "duplicate":
				var body []byte
				body, err = os.ReadFile(path)
				if err == nil {
					err = os.MkdirAll(filepath.Join(h.Files.Root(), "jobs", "archive", childJobKind), 0700)
				}
				if err == nil {
					err = os.WriteFile(filepath.Join(h.Files.Root(), "jobs", "archive", childJobKind, string(id)+".json"), body, 0600)
				}
			case "bad_envelope":
				err = os.WriteFile(path, []byte(`{"id":"different","kind":"child","state":"running"}`), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			page, err := s.ReadWorkerRoster(ctx, "p", "", "", 1)
			if scenario == "unrelated" || scenario == "duplicate" || scenario == "bad_envelope" {
				if err == nil {
					t.Fatalf("%s evidence silently accepted: %+v", scenario, page)
				}
				return
			}
			// Newest first: the unrelated child (created after the pending one) is the first page.
			if err != nil || len(page.Rows) != 1 || page.Rows[0].WorkOriginID != rosterFixtureID(t, 1) || page.Rows[0].State == seam.WorkerRosterUnavailable || page.NextCursor == "" {
				t.Fatalf("unrelated %s: %+v %v", scenario, page, err)
			}
			second, err := s.ReadWorkerRoster(ctx, "p", "", page.NextCursor, 1)
			if err != nil || len(second.Rows) != 1 || second.Rows[0].WorkOriginID != id || second.Rows[0].State != seam.WorkerRosterUnavailable || second.Rows[0].Error == nil {
				t.Fatalf("pending %s: %+v %v", scenario, second, err)
			}
		})
	}
}

func TestWorkerRosterFinalPendingSnapshotRejectsChangedRows(t *testing.T) {
	s, h := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("p", "a", "parent-a")})
	if _, err := s.children(); err != nil {
		t.Fatal(err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	id := rosterFixtureID(t, 0)
	job, err := h.Jobs.Read(string(id))
	if err != nil {
		t.Fatal(err)
	}
	producer, command, obs, _, _ := pendingCaptureFixture("roster-final")
	command.ChildWorkOriginID, obs.ChildWorkOriginID = id, id
	lease, err := reservePendingChildCapture(root, producer, command, obs, job, job, true)
	if err != nil {
		t.Fatal(err)
	}
	row := seam.WorkerRosterRow{WorkOriginID: id, State: seam.WorkerRosterAdmitted}
	if err = validateWorkerRosterPending(root, nil, []seam.WorkerRosterRow{row}); err == nil {
		lease.release()
		t.Fatal("newly pending row was published as current")
	}
	pendingWorkerRosterRow(root, &row)
	if err = validateWorkerRosterPending(root, map[seam.OpaqueID]bool{id: true}, []seam.WorkerRosterRow{row}); err != nil {
		lease.release()
		t.Fatal(err)
	}
	lease.release()
	if err = validateWorkerRosterPending(root, map[seam.OpaqueID]bool{id: true}, []seam.WorkerRosterRow{row}); err == nil {
		t.Fatal("cleared pending row was published as current uncertainty")
	}
}
