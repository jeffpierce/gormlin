package palace

// journal_state_frames.go — state frames (gormlin_bugs:580 cost 3, jeff:227).
//
// An embed, an automatic-embedding job update and an index-run step used to
// rewrite the whole snapshot (gob encode + fsync of every memory and vector)
// under the Store lock. Each now appends one journal frame carrying only what
// it changed, and replay applies that frame exactly as the commit published it.
// Four kinds share one payload; the kind names what happened:
//
//	embed       a stored vector (the whole memory record), its embedding
//	            receipt, the automatic job it settles and the index run it
//	            teaches its profile (learnFirstProfileInCommit)
//	auto_embed  automatic-embedding job states
//	index_run   index-run state: the run's fields, changed targets and issues
//	graph       a graph link or unlink's edge change (journal_graph_frames.go)
//
// The save/edit/delete frames are unchanged. The wave 2 build (61309bc1d)
// refuses a journal that holds one of these actions: its parseJournal stops at
// "palace: journal frame action or memory identity is invalid" and loads
// nothing from that database, so a frame is never dropped or misapplied. A
// clean Close folds every state frame into the snapshot first
// (store_close_checkpoint.go), so the wave 2 build opens a cleanly closed
// Palace with every vector present.

import (
	"errors"
	"reflect"
	"sort"
)

const (
	frameKindEmbed     = "embed"
	frameKindAutoEmbed = "auto_embed"
	frameKindIndexRun  = "index_run"
)

// isStateFrame reports whether action is one of the state frame kinds: the
// frames the wave 2 build cannot replay, which Close folds away.
func isStateFrame(action string) bool {
	return action == frameKindEmbed || action == frameKindAutoEmbed || action == frameKindIndexRun || action == frameKindGraph
}

// stateDelta is what a state frame changes. Memories are whole records;
// AutoEmbeds and Receipts are set; Runs are per-run deltas; Edges is a graph
// frame's edge change (nil on the other kinds).
type stateDelta struct {
	Memories   map[int64]Memory
	AutoEmbeds map[int64]autoEmbedJob
	Receipts   map[string]semanticEmbeddingReceipt
	Runs       []indexRunDelta
	Edges      *graphEdgeDelta
}

// indexRunDelta is one run's change: Removed drops it, Whole carries a new run
// in full, otherwise Run carries the run's fields (Targets and Issues nil) and
// the maps carry only the targets and issues that changed.
type indexRunDelta struct {
	RunID          string
	Removed, Whole bool
	Run            indexRun
	Targets        map[int64]indexTarget
	TargetsRemoved []int64
	Issues         map[int64]indexIssue
	IssuesRemoved  []int64
}

// stateTouch names the memories, automatic jobs and embedding receipts a
// commit replaced or added. Index runs need no names: they are compared whole,
// because cloneSnapshot copies every run anyway. command is the caller's
// command id, for the journal receipt only.
type stateTouch struct {
	command              string
	memories, autoEmbeds []int64
	receipts             []string
}

// buildStateDelta is the frame payload that turns base into candidate, or the
// cause it cannot be one (the commit then checkpoints instead). Every check is
// O(1) or O(what was touched) plus the index runs; nothing walks the memories.
func buildStateDelta(base, candidate *snapshotData, touch stateTouch) (*stateDelta, string) {
	switch {
	case base.Name != candidate.Name || base.PersistenceLineageID != candidate.PersistenceLineageID ||
		base.AppliedWALSequence != candidate.AppliedWALSequence:
		return nil, "identity_changed"
	case len(base.Memories) != len(candidate.Memories) || base.NextID != candidate.NextID:
		return nil, "memory_set_changed"
	case len(base.OutEdges) != len(candidate.OutEdges) || len(base.InEdges) != len(candidate.InEdges) ||
		base.GraphRevision != candidate.GraphRevision:
		return nil, "graph_changed"
	case len(base.BrowserImports) != len(candidate.BrowserImports) ||
		len(base.InstructionSnapshots) != len(candidate.InstructionSnapshots) || len(base.GraphReceipts) != len(candidate.GraphReceipts):
		return nil, "other_state_changed"
	}
	d := &stateDelta{}
	for _, id := range touch.memories {
		memory, old := candidate.Memories[id], base.Memories[id]
		if memory == nil || memory.ID != id || old == nil {
			return nil, "touched_memory_absent"
		}
		if memory != old {
			if d.Memories == nil {
				d.Memories = map[int64]Memory{}
			}
			d.Memories[id] = *memory
		}
	}
	added := 0
	for _, id := range touch.autoEmbeds {
		job, ok := candidate.AutoEmbeds[id]
		old, had := base.AutoEmbeds[id]
		if !ok {
			return nil, "touched_auto_embed_absent"
		}
		if _, listed := d.AutoEmbeds[id]; !had && !listed {
			added++
		}
		if !had || old != job {
			if d.AutoEmbeds == nil {
				d.AutoEmbeds = map[int64]autoEmbedJob{}
			}
			d.AutoEmbeds[id] = job
		}
	}
	if len(candidate.AutoEmbeds) != len(base.AutoEmbeds)+added {
		return nil, "auto_embed_set_changed"
	}
	added = 0
	for _, key := range touch.receipts {
		receipt, ok := candidate.EmbeddingReceipts[key]
		old, had := base.EmbeddingReceipts[key]
		if !ok {
			return nil, "touched_receipt_absent"
		}
		if _, listed := d.Receipts[key]; !had && !listed {
			added++
		}
		if !had || !reflect.DeepEqual(old, receipt) {
			if d.Receipts == nil {
				d.Receipts = map[string]semanticEmbeddingReceipt{}
			}
			d.Receipts[key] = receipt
		}
	}
	if len(candidate.EmbeddingReceipts) != len(base.EmbeddingReceipts)+added {
		return nil, "receipt_set_changed"
	}
	d.Runs = diffIndexRuns(base.IndexRuns, candidate.IndexRuns)
	return d, ""
}

func diffIndexRuns(base, candidate map[string]indexRun) []indexRunDelta {
	var out []indexRunDelta
	for id, run := range candidate {
		old, had := base[id]
		if !had {
			out = append(out, indexRunDelta{RunID: id, Whole: true, Run: run})
			continue
		}
		rd := indexRunDelta{RunID: id, Run: run}
		rd.Run.Targets, rd.Run.Issues = nil, nil
		for tid, target := range run.Targets {
			if prior, ok := old.Targets[tid]; !ok || prior != target {
				if rd.Targets == nil {
					rd.Targets = map[int64]indexTarget{}
				}
				rd.Targets[tid] = target
			}
		}
		for tid := range old.Targets {
			if _, ok := run.Targets[tid]; !ok {
				rd.TargetsRemoved = append(rd.TargetsRemoved, tid)
			}
		}
		for iid, issue := range run.Issues {
			if prior, ok := old.Issues[iid]; !ok || prior != issue {
				if rd.Issues == nil {
					rd.Issues = map[int64]indexIssue{}
				}
				rd.Issues[iid] = issue
			}
		}
		for iid := range old.Issues {
			if _, ok := run.Issues[iid]; !ok {
				rd.IssuesRemoved = append(rd.IssuesRemoved, iid)
			}
		}
		scalar := old
		scalar.Targets, scalar.Issues = nil, nil
		if len(rd.Targets)+len(rd.TargetsRemoved)+len(rd.Issues)+len(rd.IssuesRemoved) > 0 || !reflect.DeepEqual(scalar, rd.Run) {
			out = append(out, rd)
		}
	}
	for id := range base {
		if _, ok := candidate[id]; !ok {
			out = append(out, indexRunDelta{RunID: id, Removed: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunID < out[j].RunID })
	return out
}

// applyStateDelta replays a state frame onto snap, a private engine (a decoded
// snapshot at load, or a copy). It refuses a frame that names a memory or run
// snap does not have instead of inventing one.
func applyStateDelta(snap *snapshotData, d *stateDelta) error {
	if d == nil {
		return errors.New("palace: state frame has no delta")
	}
	for id, memory := range d.Memories {
		if id <= 0 || memory.ID != id {
			return errors.New("palace: state frame memory identity is invalid")
		}
		if snap.Memories[id] == nil {
			return errors.New("palace: state frame replaces an absent memory")
		}
		record := detached(memory)
		snap.Memories[id] = &record
	}
	for id, job := range d.AutoEmbeds {
		snap.AutoEmbeds[id] = job
	}
	for key, receipt := range d.Receipts {
		snap.EmbeddingReceipts[key] = receipt
	}
	for _, rd := range d.Runs {
		if err := applyIndexRunDelta(snap, rd); err != nil {
			return err
		}
	}
	if d.Edges != nil {
		return applyGraphEdgeDelta(snap, d.Edges)
	}
	return nil
}

func applyIndexRunDelta(snap *snapshotData, rd indexRunDelta) error {
	if rd.RunID == "" {
		return errors.New("palace: state frame index run identity is invalid")
	}
	if rd.Removed {
		delete(snap.IndexRuns, rd.RunID)
		return nil
	}
	if rd.Whole {
		snap.IndexRuns[rd.RunID] = cloneIndexRun(rd.Run)
		return nil
	}
	old, ok := snap.IndexRuns[rd.RunID]
	if !ok {
		return errors.New("palace: state frame updates an absent index run")
	}
	next := rd.Run
	next.Targets, next.Issues = old.Targets, old.Issues
	if next.Targets == nil {
		next.Targets = map[int64]indexTarget{}
	}
	if next.Issues == nil {
		next.Issues = map[int64]indexIssue{}
	}
	for id, target := range rd.Targets {
		next.Targets[id] = target
	}
	for _, id := range rd.TargetsRemoved {
		delete(next.Targets, id)
	}
	for id, issue := range rd.Issues {
		next.Issues[id] = issue
	}
	for _, id := range rd.IssuesRemoved {
		delete(next.Issues, id)
	}
	snap.IndexRuns[rd.RunID] = next
	return nil
}
