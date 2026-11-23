package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
)

// guard holds the child's owner operation and the lifecycle leases of the
// conversations from the caller back to the owner, after rereading the
// child's saved assignment. The rollover links were followed when the scope
// was staged; they are not read again here.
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
		!reflect.DeepEqual(record.Admission, scope.admission) || !childCommandsMatch(record.Command, record.InputKept, scope.command, nil) {
		return nil, nil, childScopeUnavailable(fmt.Errorf("the child assignment identity cannot be verified"))
	}
	lease, err := scope.store.homes.ConversationLifecycle().Acquire(ctx, scope.ids...)
	if err != nil {
		return nil, nil, err
	}
	check := func() (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return func() {}, nil
	}
	handedOff = true
	return check, func() { lease.Release(); finish() }, nil
}
