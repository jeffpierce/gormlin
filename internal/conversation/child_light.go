package conversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The full load of the child assignments (loadChildren) reads every child job
// whole: a child's file carries its captured results, so the files are most of
// the jobs folder (hundreds of megabytes on a long-used profile). Boot cannot
// wait for that before the chat paints, and does not have to: what the chat
// path asks of a finished child is who it is, not what it said. LoadChildAdmissions
// reads just the head of each child file (the admission and the command, the
// first two fields) and makes every earlier child known to
//   - the lookups that have no Store in reach (childConversation,
//     spawnedChildConversationIDs, ReadSpawnParent, validateParentOrigin), through
//     allKnownChildAdmissions, and
//   - the work origin registry and live control (registerChildWorkOrigin),
//     which is all of the child that dispatch needs.
//
// Everything that needs a child's results, publications or settlement (every
// method that calls children()) still waits for the full load, which boot
// starts right after the first window is published.

// LoadChildAdmissions is the boot-time load of the children of earlier runs.
// It needs the jobs active set (jobfiles.ListTrackedEnvelopes), not the full
// jobs index, and reads the head of each child file, in parallel. A file whose
// head does not give both fields is read whole. A child that cannot be read is
// logged; the full load reports it again if it is still unreadable.
func (s *Store) LoadChildAdmissions() error {
	st, err := s.childStateEntry()
	if err != nil {
		return err
	}
	st.lightMu.Lock()
	defer st.lightMu.Unlock()
	if st.lightLoaded || st.fullyLoaded() {
		return nil
	}
	started := time.Now()
	envelopes, err := s.homes.Jobs.ListTrackedEnvelopes(childJobKind)
	if err != nil {
		return fmt.Errorf("conversation: listing child assignment jobs: %w", err)
	}
	listed := time.Since(started)
	heads := make([]lightChild, len(envelopes))
	var wg sync.WaitGroup
	work := make(chan int)
	for w := 0; w < lightWorkers(len(envelopes)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				heads[i] = s.readLightChild(envelopes[i])
			}
		}()
	}
	for i := range envelopes {
		work <- i
	}
	close(work)
	wg.Wait()

	log := childLog(s)
	known, whole, gone, unreadable, bytes := 0, 0, 0, 0, int64(0)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.loaded {
		return nil // the full load finished first
	}
	if st.light == nil {
		st.light = make(map[seam.OpaqueID]childOriginRecord, len(heads))
	}
	for _, h := range heads {
		bytes += h.bytes
		switch {
		case h.gone:
			gone++
		case h.err != nil:
			unreadable++
			log.Warn("conversation.child.light_unreadable", "module", "conversation", "job_id", h.id, "cause", h.err.Error(),
				"effect", "this child is known when the full load of child assignments runs")
		default:
			known++
			if h.whole {
				whole++
			}
			st.light[h.rec.Admission.WorkOriginID] = h.rec
			st.indexGoalChildAdmission(h.rec.Admission)
			registerChildWorkOrigin(h.rec)
			recordChildWorkOrigin(h.rec.Admission)
		}
	}
	st.lightLoaded = true
	log.Info("conversation.child.admissions_loaded", "module", "conversation", "children", known, "read_whole", whole,
		"left_the_active_jobs", gone, "unreadable", unreadable, "bytes_read", bytes, "jobs_listed_ms", listed.Milliseconds(),
		"elapsed_ms", time.Since(started).Milliseconds(),
		"effect", "earlier children are known by id and origin; their results load with the full child load after the window is published")
	return nil
}

// lightChild is one child file's head.
type lightChild struct {
	id    string
	rec   childOriginRecord // Admission and Command only
	bytes int64
	whole bool // the head did not give both fields: the whole file was read
	gone  bool // the job left the active jobs after it was listed
	err   error
}

func lightWorkers(n int) int {
	w := runtime.NumCPU()
	if w > 8 {
		w = 8
	}
	if w > n {
		w = n
	}
	if w < 1 {
		w = 1
	}
	return w
}

func (s *Store) readLightChild(envelope jobfiles.Job) lightChild {
	out := lightChild{id: envelope.ID}
	head, n, err := s.homes.Jobs.ReadBodyHead(envelope.ID, "admission", "command")
	out.bytes = n
	if jobfiles.IsMissing(err) {
		out.gone = true
		return out
	}
	if err == nil {
		aErr, cErr := errors.New("admission missing"), errors.New("command missing")
		if raw, ok := head["admission"]; ok {
			aErr = json.Unmarshal(raw, &out.rec.Admission)
		}
		if raw, ok := head["command"]; ok {
			cErr = json.Unmarshal(raw, &out.rec.Command)
		}
		if aErr == nil && cErr == nil && out.rec.Admission.WorkOriginID != "" {
			return out
		}
		out.rec = childOriginRecord{}
	}
	// The head did not give both fields (an older layout, or a damaged file):
	// read the whole job, as the full load does.
	out.whole = true
	job, err := s.homes.Jobs.Read(envelope.ID)
	if jobfiles.IsMissing(err) {
		out.gone, out.whole = true, false
		return out
	}
	if err != nil {
		out.err = err
		return out
	}
	out.bytes += int64(len(job.Body))
	if err := json.Unmarshal(job.Body, &out.rec); err != nil || out.rec.Admission.WorkOriginID == "" {
		out.err = fmt.Errorf("the assignment body is unreadable (%v)", err)
		return out
	}
	out.rec.Results, out.rec.Publications, out.rec.Quiet, out.rec.PublicationProgress, out.rec.CaptureRefusals = nil, nil, nil, nil, nil
	return out
}

// allKnownChildAdmissions serves the lookups that have no Store in reach and
// need only a child's admission: every child of the process's loaded state,
// and every child known from the head load that the full load has not replaced
// yet. Unlike the full load it never waits.
func allKnownChildAdmissions() []childOriginRecord {
	childStates.mu.Lock()
	type rootedState struct {
		root  string
		state *childState
	}
	states := make([]rootedState, 0, len(childStates.byRoot))
	for root, st := range childStates.byRoot {
		states = append(states, rootedState{root, st})
	}
	childStates.mu.Unlock()
	var out []childOriginRecord
	for _, item := range states {
		item.state.mu.Lock()
		recs := sortedChildOrigins(item.state)
		for id, rec := range item.state.light {
			if _, loaded := item.state.origins[id]; !loaded {
				recs = append(recs, rec)
			}
		}
		item.state.mu.Unlock()
		sort.SliceStable(recs, func(a, b int) bool {
			x, y := recs[a].Admission, recs[b].Admission
			if !x.CreatedAt.Equal(y.CreatedAt) {
				return x.CreatedAt.Before(y.CreatedAt)
			}
			return x.WorkOriginID < y.WorkOriginID
		})
		for _, rec := range recs {
			rec.loadedRoot = item.root
			out = append(out, rec)
		}
	}
	return out
}
