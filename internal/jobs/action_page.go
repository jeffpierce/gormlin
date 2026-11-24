package jobs

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type actionCursor struct {
	Target  seam.JobTarget `json:"target"`
	Before  int64          `json:"before"`
	History string         `json:"history,omitempty"`
	Gap     string         `json:"gap,omitempty"`
	Torn    string         `json:"torn,omitempty"`
}
type actionPageKey struct {
	principal seam.OpaqueID
	command   seam.OpaqueID
}

func actionReceiptKey(receipt seam.JobActionReceipt) actionPageKey {
	return actionPageKey{principal: receipt.Actor.Endpoint.PrincipalID, command: receipt.CommandID}
}

type actionPageRow struct {
	offset int64
	action seam.JobAction
}

func decodeActionCursor(raw string, target seam.JobTarget) (actionCursor, error) {
	if raw == "" {
		return actionCursor{Target: target, Before: -1}, nil
	}
	bytes, err := base64.RawURLEncoding.DecodeString(raw)
	var cursor actionCursor
	if err != nil || json.Unmarshal(bytes, &cursor) != nil || cursor.Target != target ||
		(cursor.Gap == "" && cursor.Before < 0) ||
		(cursor.Gap != "" && cursor.Gap != "segment" && cursor.Gap != "link" && cursor.Gap != "tail") ||
		(cursor.Gap != "" && (cursor.Before != -1 || cursor.History == "")) ||
		(cursor.History != "" && cursor.History != defaultActionHistory && !validActionSegment(cursor.History)) ||
		(cursor.Torn != "" && cursor.Torn != defaultActionHistory && !validActionSegment(cursor.Torn)) {
		return actionCursor{}, jobErr(seam.CodeJobInvalid, "action history cursor is invalid for this job")
	}
	return cursor, nil
}

func encodeActionCursor(cursor actionCursor) string {
	raw, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// ActionPage returns newest admissions first, using their immutable journal
// offsets so later admissions or progress updates do not shift an older page.
func (s *Store) ActionPage(ctx context.Context, target seam.JobTarget, cursor string, limit int) (seam.JobActionPage, error) {
	ctx, flush := actionNoticeContext(ctx)
	defer flush()
	if err := validateTarget(target); err != nil {
		return seam.JobActionPage{}, err
	}
	position, err := decodeActionCursor(cursor, target)
	if err != nil {
		return seam.JobActionPage{}, err
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return seam.JobActionPage{}, jobErr(seam.CodeJobInvalid, "action page limit must be 1 to 100")
	}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobActionPage{}, err
	}
	var history string
	var size int64
	var uncertain bool
	func() {
		s.mu.Lock()
		defer s.unlockMutation(finish)
		var b body
		b, err = s.loadRetained(target)
		if err != nil {
			return
		}
		if err = s.settlePrepared(b); err != nil {
			return
		}
		uncertain, err = s.actionTargetIdentityUncertain(target)
		if err != nil {
			err = storeErr("read action history recovery", err)
			return
		}
		history, size, err = s.actionSnapshotRef(target, b.ActionAnchor != nil)
	}()
	if err != nil {
		return seam.JobActionPage{}, storeErr("read action history", err)
	}
	return s.pageActionSegments(ctx, target, position, history, size, limit, uncertain)
}

// Actions preserves the legacy repository interface. Product history and
// control paths use bounded pages; this compatibility method is not a cache.
func (s *Store) Actions(ctx context.Context, target seam.JobTarget) ([]seam.JobAction, error) {
	var out []seam.JobAction
	var cursor string
	for {
		page, err := s.ActionPage(ctx, target, cursor, 100)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Actions...)
		if page.NextCursor == "" {
			return out, nil
		}
		cursor = page.NextCursor
	}
}

func (s *Store) FindAction(ctx context.Context, target seam.JobTarget, id seam.OpaqueID) (seam.JobAction, bool, error) {
	ctx, flush := actionNoticeContext(ctx)
	defer flush()
	if err := ctx.Err(); err != nil {
		return seam.JobAction{}, false, err
	}
	if err := validateTarget(target); err != nil {
		return seam.JobAction{}, false, err
	}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobAction{}, false, err
	}
	defer s.unlockMutation(finish)
	_, action, _, committed, err := s.lockActionLookup(ctx, target, id, retainedAction)
	if err != nil {
		return seam.JobAction{}, false, err
	}
	return action, committed, nil
}
