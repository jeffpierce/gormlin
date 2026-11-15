package conversation

import (
	"context"
	"fmt"
	"os"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildControlGuard first holds the scoped conversation leases and rechecks
// saved evidence. check is an in-memory final fence, and its returned release
// must run before the outer release and before any callbacks or I/O.
type ChildControlGuard func(context.Context) (check func() (func(), error), release func(), err error)

type childSuccessorScope struct {
	store     *Store
	files     *TranscriptFiles
	version   uint64
	index     retainedRolloverIndex
	chain     []retainedRollover
	ids       []string
	inventory childTranscriptInventory
	fileInfo  map[seam.OpaqueID]os.FileInfo
	origin    seam.OpaqueID
	owner     seam.WorkProducerIdentity
	admission seam.ChildAdmission
	command   canonicalChildCommand
}

func childScopeUnavailable(cause error) error {
	return fmt.Errorf("child successor authority cannot be verified; refresh and retry: %w", cause)
}

func (s *Store) stageChildSuccessorScope(ctx context.Context, caller, owner seam.WorkProducerIdentity) (*childSuccessorScope, error) {
	if caller.PrincipalID == "" || caller.PrincipalID != owner.PrincipalID || caller.StandingAgentID == "" || caller.StandingAgentID != owner.StandingAgentID {
		return nil, producerUnavailable("child_parent_scope")
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	version, idle := transcriptEpochSnapshot(files)
	if !idle {
		return nil, childScopeUnavailable(fmt.Errorf("transcript changes are in progress"))
	}
	inventory, err := readChildTranscriptInventory(ctx, files)
	if err != nil {
		return nil, childScopeUnavailable(err)
	}
	index, _, err := readRetainedRollovers(ctx, files)
	if err != nil {
		return nil, childScopeUnavailable(err)
	}
	if index.unknown != nil {
		return nil, childScopeUnavailable(index.unknown)
	}
	index.propagatePredecessorIssues()
	bySuccessor := map[seam.OpaqueID]retainedRollover{}
	for _, entry := range index.facts {
		bySuccessor[entry.fact.View.Successor.ConversationID] = entry
	}
	scope := &childSuccessorScope{store: s, files: files, version: version, index: index, inventory: inventory, fileInfo: map[seam.OpaqueID]os.FileInfo{}}
	current := caller.ConversationID
	seen := map[seam.OpaqueID]bool{}
	for current != owner.ConversationID {
		if current == "" || seen[current] || len(scope.chain) >= 64 {
			return nil, childScopeUnavailable(fmt.Errorf("the retained chain is incomplete or cyclic"))
		}
		seen[current] = true
		if err := index.issues[current]; err != nil {
			return nil, childScopeUnavailable(err)
		}
		entry, ok := bySuccessor[current]
		if !ok {
			return nil, producerUnavailable("child_parent_scope")
		}
		v := entry.fact.View
		if v.Endpoint.PrincipalID != caller.PrincipalID || v.Predecessor.StandingAgentID != caller.StandingAgentID || v.Successor.StandingAgentID != caller.StandingAgentID || v.SessionMemoryRef == "" || v.HandoffMemoryRef == "" || v.Bootstrap == "" {
			return nil, childScopeUnavailable(fmt.Errorf("rollover principal, standing, or handoff is missing or inconsistent"))
		}
		if err := index.issues[v.Predecessor.ConversationID]; err != nil {
			return nil, childScopeUnavailable(err)
		}
		if err := index.checkLiveEntry(entry); err != nil {
			return nil, childScopeUnavailable(err)
		}
		scope.chain = append(scope.chain, entry)
		current = v.Predecessor.ConversationID
	}
	seen[current] = true
	for id := range seen {
		scope.ids = append(scope.ids, string(id))
		home := index.views[id]
		if home == nil {
			return nil, childScopeUnavailable(fmt.Errorf("conversation %s is unavailable", id))
		}
		path, _, err := home.path(string(id))
		if err != nil {
			return nil, childScopeUnavailable(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, childScopeUnavailable(err)
		}
		scope.fileInfo[id] = info
	}
	if err = scope.recheck(ctx); err != nil {
		return nil, err
	}
	if v, idle := transcriptEpochSnapshot(files); !idle || v != version {
		return nil, childScopeUnavailable(fmt.Errorf("transcript evidence changed during inspection"))
	}
	return scope, nil
}

func (scope *childSuccessorScope) recheck(ctx context.Context) error {
	inventory, err := readChildTranscriptInventory(ctx, scope.files)
	if err != nil || !reflect.DeepEqual(inventory, scope.inventory) {
		return childScopeUnavailable(fmt.Errorf("transcript inventory changed or is unreadable: %v", err))
	}
	for id, prior := range scope.fileInfo {
		home := scope.index.views[id]
		path, _, err := home.path(string(id))
		if err != nil {
			return childScopeUnavailable(err)
		}
		now, err := os.Stat(path)
		if err != nil || !os.SameFile(prior, now) || prior.Size() != now.Size() || !prior.ModTime().Equal(now.ModTime()) {
			return childScopeUnavailable(fmt.Errorf("conversation %s changed or is unreadable", id))
		}
		if _, err := strictRetainedRolloverFacts(ctx, home, string(id)); err != nil {
			return childScopeUnavailable(err)
		}
	}
	for _, entry := range scope.chain {
		v := entry.fact.View
		for _, coordinate := range []seam.ConversationCoordinate{v.Predecessor, *v.Successor} {
			if err := scope.index.validateCoordinate(ctx, v.CommandID, coordinate); err != nil {
				return childScopeUnavailable(err)
			}
		}
		if err := validateRolloverSuccessorSetup(ctx, scope.index.views[v.Successor.ConversationID], entry.fact); err != nil {
			return childScopeUnavailable(err)
		}
	}
	return nil
}
