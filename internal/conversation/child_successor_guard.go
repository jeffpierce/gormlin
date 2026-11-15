package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type childTranscriptInventory struct{ active, archived []string }

func readChildTranscriptInventory(ctx context.Context, files *TranscriptFiles) (childTranscriptInventory, error) {
	var out childTranscriptInventory
	archive, err := files.archiveView()
	if err != nil {
		return out, err
	}
	if out.active, err = files.ConversationIDs(ctx); err != nil {
		return out, err
	}
	if out.archived, err = archive.ConversationIDs(ctx); err != nil {
		return out, err
	}
	sort.Strings(out.active)
	sort.Strings(out.archived)
	return out, nil
}

func (scope *childSuccessorScope) guard(ctx context.Context) (func() (func(), error), func(), error) {
	finish, err := scope.store.homes.Jobs.BeginOwnerOperation(ctx, string(scope.origin))
	if err != nil {
		return nil, nil, childScopeUnavailable(err)
	}
	handedOff := false
	defer func() {
		if !handedOff {
			finish()
		}
	}()
	job, archived, err := scope.store.homes.Jobs.ReadRetained(string(scope.origin))
	if err != nil || archived || job.Kind != childJobKind {
		return nil, nil, childScopeUnavailable(fmt.Errorf("the active child assignment is unavailable"))
	}
	var record childOriginRecord
	if err = json.Unmarshal(job.Body, &record); err != nil {
		return nil, nil, childScopeUnavailable(err)
	}
	if err = validateArchiveChildRecord(job, record); err != nil {
		return nil, nil, childScopeUnavailable(err)
	}
	if err = validateRetainedChildRefusals(record); err != nil || record.Admission.Producer != scope.owner ||
		!reflect.DeepEqual(record.Admission, scope.admission) || !reflect.DeepEqual(record.Command, scope.command) {
		return nil, nil, childScopeUnavailable(fmt.Errorf("the child assignment identity cannot be verified"))
	}
	lease, err := scope.store.homes.ConversationLifecycle().Acquire(ctx, scope.ids...)
	if err != nil {
		return nil, nil, err
	}
	leaseHandedOff := false
	defer func() {
		if !leaseHandedOff {
			lease.Release()
		}
	}()
	if err = scope.recheck(ctx); err != nil {
		return nil, nil, err
	}
	check := func() (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		unlock, ok := lockTranscriptEpoch(scope.files, scope.version)
		if !ok {
			return nil, childScopeUnavailable(fmt.Errorf("transcript evidence changed during control"))
		}
		checked := false
		hubLocked := false
		defer func() {
			if !checked {
				if hubLocked {
					hub.mu.Unlock()
				}
				unlock()
			}
		}()
		var issue error
		hub.mu.Lock()
		hubLocked = true
		for _, id := range scope.ids {
			if issue = rolloverReadIssueLocked(seam.OpaqueID(id)); issue != nil {
				break
			}
		}
		if issue == nil {
			for _, entry := range scope.chain {
				if issue = checkRolloverLiveLocked(entry); issue != nil {
					break
				}
				if record := hub.rollovers[entry.fact.View.CommandID]; record != nil && (record.settling || record.preparing) {
					issue = fmt.Errorf("the rollover is still settling")
					break
				}
			}
		}
		if issue != nil {
			return nil, childScopeUnavailable(issue)
		}
		checked = true
		return func() { hub.mu.Unlock(); unlock() }, nil
	}
	handedOff = true
	leaseHandedOff = true
	return check, func() { lease.Release(); finish() }, nil
}
