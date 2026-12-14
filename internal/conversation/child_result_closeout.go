package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completed result whose source operation started a context rollover is a
// handoff closeout, not the work origin's result. Rollover intents that have
// not committed end with the process, so the fact is written onto the retained
// result itself (CloseoutRolloverCommandID in the child's job file), both when
// the rollover starts after the result and when the result is captured after
// the rollover started. A later result of the same origin supersedes the
// closeout by its own source, so the field never needs clearing.

// closeoutRolloverFor names the rollover started from the result's source
// operation, when the result is a completed closeout. It reads the links the
// hub holds and never fails; the error is kept for its callers.
func closeoutRolloverFor(_ context.Context, obs seam.ChildResultObservation) (seam.OpaqueID, error) {
	if obs.Outcome != seam.OutcomeCompleted {
		return "", nil
	}
	view, found := rolloverFromSource(obs.Source.OperationID)
	if !found {
		return "", nil
	}
	return view.CommandID, nil
}

// qualifyCapturedCloseout stamps a replayed result with the rollover its
// source operation started, when it has none yet. The caller holds
// childCloseoutMu, as for a newly captured observation.
func (s *Store) qualifyCapturedCloseout(ctx context.Context, st *childState, obs seam.ChildResultObservation) (seam.ChildResultObservation, error) {
	command, err := closeoutRolloverFor(ctx, obs)
	if err != nil || command == "" || command == obs.CloseoutRolloverCommandID {
		return obs, err
	}
	if err = s.persistCloseoutMarker(ctx, obs, command); err != nil {
		return seam.ChildResultObservation{}, fmt.Errorf("save child result %s closeout: %w", obs.ResultID, err)
	}
	st.mu.Lock()
	current, found := st.results[obs.ResultID]
	if found {
		current.CloseoutRolloverCommandID = command
		st.results[obs.ResultID] = current
		obs = current
	}
	st.mu.Unlock()
	return obs, nil
}

// markCloseoutRollover stamps the already captured completed results of the
// operation a rollover started from.
// The caller holds childCloseoutMu. Each retained marker is committed before
// its process projection changes; a retry verifies and reuses saved markers.
func (s *Store) markCloseoutRollover(ctx context.Context, operation, command seam.OpaqueID) error {
	if operation == "" {
		return nil
	}
	st, err := s.children()
	if err != nil {
		return err
	}
	// Captures reserve under childCloseoutMu before their durable replacement.
	// A released-but-unconfirmed attempt must not become rollover evidence just
	// because its bytes happen to be visible to the retained scan.
	if err = checkPendingChildCaptureOperation(st.root, operation); err != nil {
		return err
	}
	marked, err := s.retainedCloseoutResults(ctx, st, operation)
	if err != nil {
		return err
	}
	sort.Slice(marked, func(i, j int) bool {
		if marked[i].ChildWorkOriginID != marked[j].ChildWorkOriginID {
			return marked[i].ChildWorkOriginID < marked[j].ChildWorkOriginID
		}
		return marked[i].ResultID < marked[j].ResultID
	})
	var finish []func()
	defer func() {
		for i := len(finish) - 1; i >= 0; i-- {
			finish[i]()
		}
	}()
	owners := make(map[seam.OpaqueID]bool)
	for _, r := range marked {
		if owners[r.ChildWorkOriginID] {
			continue
		}
		done, beginErr := s.homes.Jobs.BeginOwnerOperation(ctx, string(r.ChildWorkOriginID))
		if beginErr != nil {
			return beginErr
		}
		owners[r.ChildWorkOriginID] = true
		finish = append(finish, done)
	}
	for _, r := range marked {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = s.persistCloseoutMarker(ctx, r, command); err != nil {
			return fmt.Errorf("save child result %s closeout: %w", r.ResultID, err)
		}
		st.mu.Lock()
		current, exists := st.results[r.ResultID]
		if exists {
			current.CloseoutRolloverCommandID = command
			st.results[r.ResultID] = current
		}
		st.mu.Unlock()
		s.log.Info("conversation.child.closeout_marked", "module", "conversation", "result_id", r.ResultID, "child_origin_id", r.ChildWorkOriginID,
			"operation_id", operation, "command_id", command)
	}
	return nil
}

func (s *Store) persistCloseoutMarker(ctx context.Context, obs seam.ChildResultObservation, command seam.OpaqueID) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	childJobMu.Lock()
	var notify func()
	defer func() {
		childJobMu.Unlock()
		if notify != nil {
			finishAfterStateNotifications(ctx, notify)
		}
	}()
	job, _, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	if err != nil {
		return err
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		return err
	}
	if job.Kind != childJobKind || rec.Admission.WorkOriginID != obs.ChildWorkOriginID || rec.Admission.Producer != obs.Producer || rec.Admission.Child != obs.Child || rec.Admission.Destination != obs.Parent {
		return fmt.Errorf("child assignment identity changed")
	}
	// A result written twice keeps both rows, and a reload keeps the last one
	// (adoptChildRecords), so every row of the result gets the marker.
	found, stamped := 0, 0
	for i := range rec.Results {
		r := &rec.Results[i]
		if r.ResultID != obs.ResultID {
			continue
		}
		if r.ChildWorkOriginID != obs.ChildWorkOriginID || r.ReceiptID != obs.ReceiptID || r.ResultSequence != obs.ResultSequence ||
			r.Source != obs.Source || r.Outcome != obs.Outcome || r.Producer != obs.Producer || r.Child != obs.Child || r.Parent != obs.Parent {
			return fmt.Errorf("retained child result identity changed")
		}
		found++
		if r.CloseoutRolloverCommandID != "" {
			if r.CloseoutRolloverCommandID != command {
				return fmt.Errorf("child result already names a different rollover")
			}
			continue
		}
		r.CloseoutRolloverCommandID = command
		stamped++
	}
	if found == 0 {
		return fmt.Errorf("retained child result is missing")
	}
	if stamped == 0 {
		return nil
	}
	if job.Body, err = json.Marshal(rec); err != nil {
		return err
	}
	if err = s.homes.Jobs.WriteDeferred(job, &notify); err != nil {
		return err
	}
	if found > 1 {
		s.log.Info("conversation.child.closeout_rows_marked", "module", "conversation", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID,
			"command_id", command, "rows", found, "stamped", stamped)
	}
	return nil
}

// ChildResultCloseoutRollover reads the rollover a retained result closed out,
// from the result in the child's job file. Results written before the field
// existed carry none and read as an ordinary result.
func (s *Store) ChildResultCloseoutRollover(resultID seam.OpaqueID) (seam.OpaqueID, bool) {
	st, err := s.children()
	if err != nil {
		return "", false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	r, ok := st.results[resultID]
	return r.CloseoutRolloverCommandID, ok && r.CloseoutRolloverCommandID != ""
}
