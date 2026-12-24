package review

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// After a restart the pane opens the newest undecided change of a
// conversation. The files are read back in the order of their random names, so
// the name must not decide.
func TestShownAfterRestartIsTheNewestUndecided(t *testing.T) {
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	snapshot := Snapshot{Files: []FileChange{fileChange("a.txt", "before", "after")}} // loading checks its digest
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Digest = digest(raw)
	type change struct {
		id, state string
		created   time.Time
	}
	for _, c := range []struct {
		name    string
		changes []change
		want    seam.OpaqueID
	}{
		{"newest has the first name", []change{{"a", "proposed", at.Add(time.Hour)}, {"b", "proposed", at}, {"c", "proposed", at.Add(time.Minute)}}, "a"},
		{"newest has a middle name", []change{{"a", "proposed", at}, {"b", "proposed", at.Add(time.Hour)}, {"c", "proposed", at.Add(time.Minute)}}, "b"},
		{"a decided change is passed over", []change{{"a", "proposed", at.Add(time.Minute)}, {"b", "rejected", at.Add(time.Hour)}, {"c", "proposed", at}}, "a"},
		{"same instant", []change{{"a", "proposed", at}, {"c", "proposed", at}, {"b", "proposed", at}}, "c"},
		{"none undecided", []change{{"a", "rejected", at}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			files, err := filestore.New(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			open := func() *Store {
				bk := newBook(jobfiles.New(files, quiet()), quiet())
				bk.files = files
				return &Store{book: bk, log: quiet()}
			}
			before := open()
			if err := before.book.with(func() error {
				for _, p := range c.changes {
					before.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: Proposal{ID: seam.OpaqueID(p.id),
						RunID: seam.OpaqueID(chatRunPrefix + p.id), State: p.state, Revision: 1, CreatedAt: p.created, Snapshot: snapshot}})
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			reply, mine, err := open().shownQuery(context.Background(), seam.ReviewQuery{Action: seam.ReviewQueryShown})
			if err != nil || !mine {
				t.Fatalf("shown query: mine %v, %v", mine, err)
			}
			if c.want == "" {
				if reply.Proposal != nil {
					t.Fatalf("opened %+v, want nothing", reply.Proposal)
				}
				return
			}
			if reply.Proposal == nil || reply.Proposal.ID != c.want || reply.Proposal.RunID != chatRunPrefix+c.want {
				t.Fatalf("opened %+v, want %s", reply.Proposal, c.want)
			}
		})
	}
}
