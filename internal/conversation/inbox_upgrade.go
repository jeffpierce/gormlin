package conversation

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// LegacyInbox collects only the outstanding jobs in an offline profile. The
// upgrade tool feeds it fact lines in file order, including the unindexed
// middle that a running application's bounded history reads cannot see.
type LegacyInbox struct {
	home   *homes.Homes
	jobs   *jobs.Store
	rows   []seam.JobResultOutboxRecord
	wakes  map[seam.OpaqueID]*jobWakeReplay
	claims inboxClaimHistory
}

func OpenLegacyInbox(h *homes.Homes) (*LegacyInbox, error) {
	j := jobs.NewStore(h, nil)
	rows, err := j.LegacyJobResults()
	if err != nil {
		return nil, err
	}
	x := &LegacyInbox{home: h, jobs: j, rows: rows, wakes: make(map[seam.OpaqueID]*jobWakeReplay, len(rows))}
	for _, row := range rows {
		x.wakes[row.Publication.Wake.WorkOriginID] = &jobWakeReplay{}
	}
	return x, nil
}

func (x *LegacyInbox) Observe(conversation string, name string, value json.RawMessage) error {
	if name != jobResultWakeFact || len(x.rows) == 0 {
		return nil
	}
	var fact jobWakeFact
	if err := json.Unmarshal(value, &fact); err != nil {
		return err
	}
	if r := x.wakes[fact.ItemID]; r != nil {
		r.observeLegacy(seam.OpaqueID(conversation), fact, &x.claims)
	}
	return nil
}

// Finish writes the normal queue line first. If saving the job fails, a
// rerun finds that same line and completes the handoff. No turn is started.
func (x *LegacyInbox) Finish(ctx context.Context) (int, error) {
	if len(x.rows) == 0 {
		return 0, nil
	}
	var f flightMemory
	q, err := f.inboxQueueAt(x.home)
	if err != nil {
		return 0, err
	}
	lines, read := q.takeReplay()
	if read.err != nil {
		return 0, read.err
	}
	for _, line := range lines {
		f.inboxSeq = max(f.inboxSeq, line.Item.ArrivalSequence)
	}
	sort.Slice(x.rows, func(i, j int) bool { return x.rows[i].Publication.CreatedAt.Before(x.rows[j].Publication.CreatedAt) })
	n := 0
	for _, row := range x.rows {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		pub := row.Publication
		wake := pub.Wake
		id := wake.WorkOriginID
		r := x.wakes[id]
		if !q.open[id] && !r.withdrawn && !x.claims.claimed(id) {
			if r.prepared == nil {
				continue
			}
			cmd := r.prepared.Command
			item, err := prepareWakeInbox(wake.Producer, *cmd, wake, cmd.Destination)
			if err != nil {
				return n, err
			}
			item.item.ArrivalSequence = f.nextInboxSequence()
			replay := &inboxReplay{
				Kind: wake.Producer.Kind, Principal: wake.Producer.PrincipalID,
				Admission: &wake, Command: cmd,
				Job: &queuedJobResult{Source: row.Result.Source, ReceiptID: pub.ReceiptID, CreatedAt: pub.CreatedAt},
			}
			if err := q.queued(replayQueueLine(item.item, replay)); err != nil {
				return n, err
			}
			n++
		}
		if err := x.jobs.EnrollQueuedJobResult(ctx, row.Result.Source, *pub); err != nil {
			return n, err
		}
	}
	return n, nil
}
