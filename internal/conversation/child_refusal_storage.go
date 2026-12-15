package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusalAuthorities is protected by childJobMu. The epoch prevents a cursor
// from an earlier process from silently skipping facts after job deletion.
var refusalAuthorities = map[string]*refusalAuthority{}

type refusalAuthority struct {
	epoch seam.OpaqueID
	high  int64
}

func refusalAuthorityLocked(root string) *refusalAuthority {
	a := refusalAuthorities[root]
	if a == nil {
		a = &refusalAuthority{epoch: seam.NewOpaqueID()}
		refusalAuthorities[root] = a
	}
	return a
}

// retainedRefusals reads a placement-locked snapshot of active and archived
// jobs without silently skipping unreadable evidence.
func (s *Store) retainedRefusals(ctx context.Context) ([]seam.ChildResultCaptureRefusal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	jobs, err := s.homes.Jobs.ListRetainedStrict(childJobKind)
	if err != nil {
		return nil, fmt.Errorf("read retained child capture failures: %w", err)
	}
	var all []seam.ChildResultCaptureRefusal
	sequences := map[int64]seam.OpaqueID{}
	ids := map[seam.OpaqueID]bool{}
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var rec childOriginRecord
		if err := json.Unmarshal(job.Body, &rec); err != nil {
			slog.Default().Warn("child capture failures: a child job could not be read; it is passed over", "module", string(seam.ModuleConversation),
				"job_id", job.ID, "cause", err.Error())
			continue
		}
		for _, r := range rec.CaptureRefusals {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if ids[r.RefusalID] {
				continue
			}
			ids[r.RefusalID] = true
			sequences[r.Sequence] = r.RefusalID
			all = append(all, r)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Sequence < all[j].Sequence })
	return all, nil
}

// originRefusals reads the capture failures saved on one child's own job,
// the only place a refusal for that child is kept.
func (s *Store) originRefusals(origin seam.OpaqueID) ([]seam.ChildResultCaptureRefusal, error) {
	job, _, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil {
		return nil, fmt.Errorf("read child capture failures: %w", err)
	}
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil {
		return nil, fmt.Errorf("child assignment %s could not be read", origin)
	}
	return rec.CaptureRefusals, nil
}

func (s *Store) persistCaptureRefusal(ctx context.Context, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand, out seam.ChildResultCaptureRefusal) (seam.ChildResultCaptureRefusal, bool, error) {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return out, false, err
	}
	childJobMu.Lock()
	var notify func()
	defer func() {
		childJobMu.Unlock()
		if notify != nil {
			finishAfterStateNotifications(ctx, notify)
		}
	}()
	all, err := s.retainedRefusals(ctx)
	if err != nil {
		return out, false, err
	}
	a := refusalAuthorityLocked(root)
	for _, existing := range all {
		if existing.Sequence > a.high {
			a.high = existing.Sequence
		}
	}
	job, _, err := s.homes.Jobs.ReadRetained(string(command.ChildWorkOriginID))
	if err != nil {
		return out, false, fmt.Errorf("read child assignment for capture failure: %w", err)
	}
	var rec childOriginRecord
	if job.Kind != childJobKind {
		return out, false, fmt.Errorf("child capture failure: job %s has kind %q, not %q", job.ID, job.Kind, childJobKind)
	}
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		return out, false, fmt.Errorf("child capture failure: decode child assignment %s: %w", job.ID, err)
	}
	// A failure already saved for this source is the answer; the newest one wins.
	var saved *seam.ChildResultCaptureRefusal
	for i := range all {
		existing := &all[i]
		if existing.ChildWorkOriginID == command.ChildWorkOriginID && existing.Source.Kind == command.Source.Kind && existing.Source.ReceiptID == command.Source.ReceiptID {
			saved = existing
		}
	}
	if saved != nil {
		return *saved, false, nil
	}
	if a.high == int64(^uint64(0)>>1) {
		return out, false, fmt.Errorf("child capture failure sequence is exhausted")
	}
	out.Sequence = a.high + 1
	rec.CaptureRefusals = append(rec.CaptureRefusals, out)
	job.Body, err = json.Marshal(rec)
	if err != nil {
		return out, false, fmt.Errorf("encode child capture failure: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return out, false, err
	}
	// A failed replacement may have written this sequence. Keep the high-water
	// mark even when acknowledgement is uncertain; a gap is safe to skip.
	a.high = out.Sequence
	if err = s.homes.Jobs.WriteDeferred(job, &notify); err != nil {
		return out, false, fmt.Errorf("save child capture failure: %w", err)
	}
	return out, true, nil
}
