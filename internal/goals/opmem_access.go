package goals

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Every access to opMemory's maps goes through these methods, each taking o.mu for the one map operation.
// A caller that needs "check, then write" over two of them is serialized by the goal or operation lock it
// already holds (goal_locks.go), or uses reserveBinding, which does both in one hold.

func (o *opMemory) snapshot(operation seam.OpaqueID) (seam.GoalExecutionSnapshot, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	snap, ok := o.snapshots[operation]
	return snap, ok
}

func (o *opMemory) putSnapshot(snap seam.GoalExecutionSnapshot) {
	o.mu.Lock()
	o.snapshots[snap.OperationID] = snap
	o.mu.Unlock()
}

func (o *opMemory) selection(operation seam.OpaqueID) (selectionRecord, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	sel, ok := o.selections[operation]
	return sel, ok
}

func (o *opMemory) putSelection(operation seam.OpaqueID, rec selectionRecord) {
	o.mu.Lock()
	o.selections[operation] = rec
	o.mu.Unlock()
}

func (o *opMemory) dropSelection(operation seam.OpaqueID) {
	o.mu.Lock()
	delete(o.selections, operation)
	o.mu.Unlock()
}

func (o *opMemory) dagSource(operation seam.OpaqueID) (seam.DAGGoalSource, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	src, ok := o.dagSources[operation]
	return src, ok
}

func (o *opMemory) putDAGSource(operation seam.OpaqueID, src seam.DAGGoalSource) {
	o.mu.Lock()
	o.dagSources[operation] = src
	o.dagNext++
	o.dagOrder[operation] = o.dagNext
	o.mu.Unlock()
}

func (o *opMemory) binding(item seam.OpaqueID) (inboxBinding, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	b, ok := o.bindings[item]
	return b, ok
}

func (o *opMemory) putBinding(b inboxBinding) {
	o.mu.Lock()
	o.bindings[b.InboxItemID] = b
	o.mu.Unlock()
}

// reserveBinding records b unless its inbox item is already bound; it returns the existing binding when it is.
func (o *opMemory) reserveBinding(b inboxBinding) (existing inboxBinding, taken bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if old, ok := o.bindings[b.InboxItemID]; ok {
		return old, true
	}
	o.bindings[b.InboxItemID] = b
	return inboxBinding{}, false
}

// dropBinding removes the binding of item when it still belongs to decision (a reservation whose save failed).
func (o *opMemory) dropBinding(item, decision seam.OpaqueID) {
	o.mu.Lock()
	if b, ok := o.bindings[item]; ok && b.DecisionID == decision {
		delete(o.bindings, item)
	}
	o.mu.Unlock()
}

// bindingForDecision finds the inbox item bound to a continuation decision.
func (o *opMemory) bindingForDecision(decision seam.OpaqueID) (seam.OpaqueID, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for item, b := range o.bindings {
		if b.DecisionID == decision {
			return item, true
		}
	}
	return "", false
}

// allBindings is a copy of every binding, so a caller can read goal files for them without holding o.mu.
func (o *opMemory) allBindings() []inboxBinding {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]inboxBinding, 0, len(o.bindings))
	for _, b := range o.bindings {
		out = append(out, b)
	}
	return out
}

// primarySnapshots lists the goal's primary operation snapshots captured in this process, unordered.
func (o *opMemory) primarySnapshots(goalID seam.OpaqueID) []seam.GoalExecutionSnapshot {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []seam.GoalExecutionSnapshot
	for _, snap := range o.snapshots {
		if snap.GoalID == goalID && snap.WorkRole == "primary" {
			out = append(out, snap)
		}
	}
	return out
}

// goalCounts counts the snapshots and selections this process holds for a goal.
func (o *opMemory) goalCounts(goalID seam.OpaqueID) (snapshots, selections uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, snap := range o.snapshots {
		if snap.GoalID == goalID {
			snapshots++
		}
	}
	for _, sel := range o.selections {
		if sel.ExplicitGoalID == goalID {
			selections++
			continue
		}
		for _, id := range sel.ExplicitGoalIDs {
			if id == goalID {
				selections++
				break
			}
		}
	}
	return snapshots, selections
}

// dagSourceOperations lists the operations whose Jobs source is this exact run, work origin and caller,
// in the order their sources were put (oldest first), with each one's put sequence.
func (o *opMemory) dagSourceOperations(runID, origin, caller seam.OpaqueID) (operations []seam.OpaqueID, seqs []uint64, sawSource bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for op, src := range o.dagSources {
		if src.RunID == runID && src.WorkOriginID == origin && src.CallerOperationID == caller {
			operations = append(operations, op)
		}
	}
	sort.Slice(operations, func(i, j int) bool { return o.dagOrder[operations[i]] < o.dagOrder[operations[j]] })
	for _, op := range operations {
		seqs = append(seqs, o.dagOrder[op])
	}
	return operations, seqs, len(operations) > 0
}
