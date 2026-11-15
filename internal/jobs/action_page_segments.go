package jobs

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// actionPreviousSegment follows only the committed pointer's exact v2 damage
// manifest. V1 damage files are copies of a prefix already in the current
// segment, not additional history.
func (s *Store) actionPreviousSegment(target seam.JobTarget, history string) (string, *seam.JobAction, error) {
	if history == defaultActionHistory {
		return "", nil, nil
	}
	if !validActionSegment(history) {
		return "", nil, fmt.Errorf("action history segment identity is invalid")
	}
	id := strings.TrimSuffix(strings.TrimPrefix(history, "history-segment-"), ".jsonl")
	damage, ok := s.readDamageManifest(target, "history-"+id+".json")
	if !ok || damage.Version != 2 || damage.Digest != id || damage.Original == history {
		return "", nil, fmt.Errorf("action history predecessor is unavailable")
	}
	if damage.Anchor != nil && damage.Anchor.Receipt.JobTarget != target {
		return "", nil, fmt.Errorf("action history copied anchor target differs")
	}
	return damage.Original, damage.Anchor, nil
}

// pageActionSegments follows a constant-memory chain of immutable segments.
// A gap receives a retry cursor rather than an empty end-of-history claim.
func (s *Store) pageActionSegments(ctx context.Context, target seam.JobTarget, position actionCursor,
	active string, activeSize int64, limit int, uncertain bool) (seam.JobActionPage, error) {
	page := seam.JobActionPage{Actions: []seam.JobAction{}}
	torn := position.Torn
	origins := make(map[actionPageKey]string, limit)
	finish := func() (seam.JobActionPage, error) {
		if err := s.actionPageLaterProgress(ctx, target, active, activeSize, page.Actions, origins); err != nil {
			if ctx.Err() != nil {
				return seam.JobActionPage{}, ctx.Err()
			}
			page.IncompleteReason = seam.JobReplayPriorTargetUnknown
			s.log.Warn("job action later progress unavailable", "module", "jobs", "job_id", target.JobID, "cause", err.Error(), "effect", "retained actions shown with incomplete progress")
		}
		if page.NextCursor == "" && torn != "" {
			page.IncompleteReason = seam.JobReplayPriorTargetUnknown
			page.NextCursor = encodeActionCursor(actionCursor{Target: target, Before: -1, History: torn, Gap: "tail"})
		}
		return page, nil
	}
	gap := func(history, kind string, retry bool, cause error) (seam.JobActionPage, error) {
		var err error
		page, err = actionPageGap(page, target, history, kind, torn, retry, cause)
		if err != nil {
			return seam.JobActionPage{}, err
		}
		return finish()
	}
	if uncertain {
		page.IncompleteReason = seam.JobReplayPriorTargetUnknown
	}
	history := active
	if position.History == "" && position.Before >= 0 {
		position.History = defaultActionHistory // v1 cursor
	}
	seeking := position.History != ""
	var skip *seam.JobAction
	var last actionCursor
	// Floyd cycle detection avoids retaining a set of every historical segment.
	slow, fast := active, active
	for {
		if err := ctx.Err(); err != nil {
			return seam.JobActionPage{}, err
		}
		if seeking && history != position.History {
			previous, anchor, err := s.actionPreviousSegment(target, history)
			if err != nil || previous == "" {
				return seam.JobActionPage{}, jobErr(seam.CodeJobInvalid, "action history changed after recovery; refresh history to continue")
			}
			history, skip = previous, anchor
		} else {
			seeking = false
			if position.Gap == "tail" && history == active {
				return seam.JobActionPage{}, jobErr(seam.CodeJobInvalid, "action history changed after recovery; refresh history to continue")
			}
			if position.Gap == "link" {
				previous, anchor, err := s.actionPreviousSegment(target, history)
				if err != nil {
					return seam.JobActionPage{}, storeErr("read older action history", err)
				}
				if previous == "" {
					return finish()
				}
				history, skip = previous, anchor
				position = actionCursor{Target: target, Before: -1}
			}
			size := activeSize
			if history != active {
				var err error
				var segmentTorn bool
				size, segmentTorn, err = s.actionSegmentSize(target, history)
				if err != nil {
					return gap(history, "segment", position.Gap != "", err)
				}
				if position.Gap == "tail" && segmentTorn {
					return seam.JobActionPage{}, storeErr("read older action history", fmt.Errorf("action history tail is still incomplete"))
				}
				if segmentTorn && torn == "" {
					torn = history
				}
			}
			before := int64(-1)
			if position.History == history && position.Gap == "" {
				before = position.Before
			}
			rows, more, err := s.actionSegmentPage(ctx, target, history, size, before, limit-len(page.Actions), skip)
			if err != nil {
				if ctx.Err() != nil {
					return seam.JobActionPage{}, ctx.Err()
				}
				return gap(history, "segment", position.Gap != "", err)
			}
			position = actionCursor{Target: target, Before: -1}
			for _, row := range rows {
				page.Actions = append(page.Actions, row.action)
				origins[actionReceiptKey(row.action.Receipt)] = history
				last = actionCursor{Target: target, Before: row.offset, History: history, Torn: torn}
			}
			if more {
				page.NextCursor = encodeActionCursor(last)
				return finish()
			}
			previous, anchor, err := s.actionPreviousSegment(target, history)
			if err != nil {
				return gap(history, "link", false, err)
			}
			if previous == "" {
				return finish()
			}
			if len(page.Actions) == limit {
				page.NextCursor = encodeActionCursor(last)
				return finish()
			}
			history, skip = previous, anchor
		}
		var err error
		slow, _, err = s.actionPreviousSegment(target, slow)
		if err == nil && fast != "" {
			fast, _, err = s.actionPreviousSegment(target, fast)
		}
		if err == nil && fast != "" {
			fast, _, err = s.actionPreviousSegment(target, fast)
		}
		if err == nil && slow != "" && slow == fast {
			return seam.JobActionPage{}, jobErr(seam.CodeJobConflict, "action history segment chain contains a cycle")
		}
	}
}

func actionPageGap(page seam.JobActionPage, target seam.JobTarget, history, kind, torn string, retry bool, cause error) (seam.JobActionPage, error) {
	if retry {
		return seam.JobActionPage{}, storeErr("read older action history", cause)
	}
	page.IncompleteReason = seam.JobReplayPriorTargetUnknown
	page.NextCursor = encodeActionCursor(actionCursor{Target: target, Before: -1, History: history, Gap: kind, Torn: torn})
	return page, nil
}

// skipCopiedAnchor suppresses only the exact receipt copied across a segment
// boundary; same command with a different receipt is a conflict, not a dedupe.
func skipCopiedAnchor(action seam.JobAction, anchor *seam.JobAction) (bool, error) {
	if anchor == nil || actionReceiptKey(action.Receipt) != actionReceiptKey(anchor.Receipt) {
		return false, nil
	}
	if !reflect.DeepEqual(action.Receipt, anchor.Receipt) {
		return false, fmt.Errorf("copied action anchor conflicts with retained receipt")
	}
	return true, nil
}
