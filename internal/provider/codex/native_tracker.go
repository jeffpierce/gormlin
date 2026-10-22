package codex

import "sort"

// nativeToolTracker keeps provider item lifecycle state for one exact turn.
// It deliberately records IDs only; provider bodies and output never enter
// diagnostics or lifecycle bookkeeping.
type nativeToolTracker struct {
	pending   map[string]nativePending
	completed map[string]struct{}
	nextIndex int
}

type nativePending struct {
	kind  string
	index int
}

func newNativeToolTracker() nativeToolTracker {
	return nativeToolTracker{pending: map[string]nativePending{}, completed: map[string]struct{}{}}
}

func (t *nativeToolTracker) start(id, kind string) (string, int) {
	if _, ok := t.completed[id]; ok {
		return "start_after_completion", -1
	}
	if _, ok := t.pending[id]; ok {
		return "duplicate_start", -1
	}
	index := t.nextIndex
	t.nextIndex++
	t.pending[id] = nativePending{kind: kind, index: index}
	return "", index
}

func (t *nativeToolTracker) complete(id, kind string) (string, int) {
	if _, ok := t.completed[id]; ok {
		return "duplicate_completion", -1
	}
	if started, ok := t.pending[id]; ok {
		if started.kind != kind {
			return "kind_mismatch", -1
		}
		delete(t.pending, id)
		t.completed[id] = struct{}{}
		return "", started.index
	}
	index := t.nextIndex
	t.nextIndex++
	t.completed[id] = struct{}{}
	return "", index
}

func (t *nativeToolTracker) has(id string) bool {
	_, ok := t.pending[id]
	return ok
}

func (t *nativeToolTracker) pendingIDs() []string {
	ids := make([]string, 0, len(t.pending))
	for id := range t.pending {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
