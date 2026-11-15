package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type retainedRollover struct {
	fact     rolloverFact
	archived bool
}

type retainedRolloverIndex struct {
	facts   []retainedRollover
	views   map[seam.OpaqueID]*TranscriptFiles
	issues  map[seam.OpaqueID]error
	unknown error
}

func (r *retainedRolloverIndex) issue(err error, ids ...seam.OpaqueID) {
	for _, id := range ids {
		if id != "" {
			r.issues[id] = errors.Join(r.issues[id], err)
		}
	}
}

// readRetainedRollovers reads both homes, without ever settling an archive.
// Duplicate exact fact writes are harmless; incompatible claims are not.
func readRetainedRollovers(ctx context.Context, active *TranscriptFiles) (retainedRolloverIndex, int, error) {
	out := retainedRolloverIndex{views: make(map[seam.OpaqueID]*TranscriptFiles), issues: make(map[seam.OpaqueID]error)}
	archive, err := active.archiveView()
	if err != nil {
		return out, 0, err
	}
	var scanned int
	for _, home := range []struct {
		files    *TranscriptFiles
		archived bool
	}{{active, false}, {archive, true}} {
		ids, err := home.files.ConversationIDs(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return out, scanned, ctx.Err()
			}
			out.unknown = errors.Join(out.unknown, err)
			continue
		}
		scanned += len(ids)
		for _, name := range ids {
			id := seam.OpaqueID(name)
			if _, duplicate := out.views[id]; duplicate {
				err := fmt.Errorf("rollover: transcript %s exists in both homes", id)
				out.issue(err, id)
				out.unknown = errors.Join(out.unknown, err)
				continue
			}
			out.views[id] = home.files
			raws, err := strictRetainedRolloverFacts(ctx, home.files, name)
			if err != nil {
				if ctx.Err() != nil {
					return out, scanned, ctx.Err()
				}
				err = fmt.Errorf("read rollover facts for %s: %w", id, err)
				out.issue(err, id)
				out.unknown = errors.Join(out.unknown, err)
				continue
			}
			var saved *rolloverFact
			for _, raw := range raws {
				var fact rolloverFact
				if err = json.Unmarshal(raw, &fact); err != nil {
					err = fmt.Errorf("decode rollover fact for %s: %w", id, err)
					out.issue(err, id)
					out.unknown = errors.Join(out.unknown, err)
					continue
				}
				if err = validateRetainedRollover(id, fact); err != nil {
					out.issue(err, id, fact.View.Predecessor.ConversationID)
					if fact.View.Predecessor.ConversationID == "" {
						out.unknown = errors.Join(out.unknown, err)
					}
					continue
				}
				if saved != nil && !reflect.DeepEqual(*saved, fact) {
					err = fmt.Errorf("rollover: conflicting facts for successor %s", id)
					out.issue(err, id, saved.View.Predecessor.ConversationID, fact.View.Predecessor.ConversationID)
					continue
				}
				copy := fact
				saved = &copy
			}
			if saved != nil {
				out.facts = append(out.facts, retainedRollover{*saved, home.archived})
			}
		}
	}
	sort.Slice(out.facts, func(i, j int) bool {
		a, b := out.facts[i].fact.View, out.facts[j].fact.View
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.CommandID < b.CommandID
	})
	out.validateGraph()
	return out, scanned, nil
}

// Normal transcript replay tolerates a torn final line. That is unsafe for a
// successor index: the torn line may be the only link to another conversation.
func strictRetainedRolloverFacts(ctx context.Context, files *TranscriptFiles, name string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files.mu.Lock()
	defer files.mu.Unlock()
	if files.uncertain[name] {
		return nil, fmt.Errorf("transcript %s has an uncertain write", name)
	}
	path, transcriptID, err := files.path(name)
	if err != nil {
		return nil, err
	}
	state, err := readTranscriptFile(path, name, transcriptID, true)
	if err != nil {
		return nil, err
	}
	var facts []json.RawMessage
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factRollover {
			facts = append(facts, append(json.RawMessage(nil), line.Value...))
		}
	}
	return facts, nil
}

func validateRetainedRollover(id seam.OpaqueID, fact rolloverFact) error {
	v := fact.View
	if v.Phase != "committed" || !boundedIdentity(string(v.CommandID), 512) || v.Successor == nil ||
		!archiveChildCoordinateValid(v.Predecessor) || !archiveChildCoordinateValid(*v.Successor) ||
		v.Successor.ConversationID != id || v.Predecessor.ConversationID == id ||
		v.Predecessor.StandingAgentID != v.Successor.StandingAgentID ||
		(fact.Start.CommandID != "" && fact.Start.CommandID != v.CommandID) {
		return fmt.Errorf("rollover: invalid committed identity in successor %s", id)
	}
	return nil
}

func (r *retainedRolloverIndex) validateGraph() {
	commands := map[seam.OpaqueID]seam.ContextRollover{}
	next := map[seam.OpaqueID]seam.OpaqueID{}
	for _, entry := range r.facts {
		v := entry.fact.View
		if old, exists := commands[v.CommandID]; exists {
			r.issue(fmt.Errorf("rollover: duplicate command %s", v.CommandID), old.Predecessor.ConversationID, old.Successor.ConversationID, v.Predecessor.ConversationID, v.Successor.ConversationID)
		}
		commands[v.CommandID] = v
		if prior := next[v.Predecessor.ConversationID]; prior != "" {
			r.issue(fmt.Errorf("rollover: predecessor %s has conflicting successors", v.Predecessor.ConversationID), v.Predecessor.ConversationID, prior, v.Successor.ConversationID)
		}
		next[v.Predecessor.ConversationID] = v.Successor.ConversationID
	}
	state := map[seam.OpaqueID]uint8{}
	for start := range next {
		var path []seam.OpaqueID
		for id := start; id != "" && state[id] != 2; id = next[id] {
			if state[id] == 1 {
				err := fmt.Errorf("rollover: successor cycle at %s", id)
				r.issue(err, path...)
				break
			}
			state[id] = 1
			path = append(path, id)
		}
		for _, id := range path {
			state[id] = 2
		}
	}
}

func (r retainedRolloverIndex) validatePredecessors(ctx context.Context) error {
	for _, entry := range r.facts {
		if err := r.validateCoordinate(ctx, entry.fact.View.CommandID, entry.fact.View.Predecessor); err != nil {
			return err
		}
	}
	return nil
}

func (r retainedRolloverIndex) validateCoordinates(ctx context.Context) error {
	for _, entry := range r.facts {
		v := entry.fact.View
		for _, coordinate := range []seam.ConversationCoordinate{v.Predecessor, *v.Successor} {
			if err := r.validateCoordinate(ctx, v.CommandID, coordinate); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r retainedRolloverIndex) validateCoordinate(ctx context.Context, command seam.OpaqueID, coordinate seam.ConversationCoordinate) error {
	files := r.views[coordinate.ConversationID]
	if files == nil {
		return fmt.Errorf("rollover %s: conversation %s is unavailable", command, coordinate.ConversationID)
	}
	var root ConversationRoot
	found, err := files.ReadFact(ctx, string(coordinate.ConversationID), factRoot, &root)
	if err != nil {
		return fmt.Errorf("rollover %s: read owner %s: %w", command, coordinate.ConversationID, err)
	}
	if !found || root.StandingAgentID != string(coordinate.StandingAgentID) {
		return fmt.Errorf("rollover %s: owner %s is missing or inconsistent", command, coordinate.ConversationID)
	}
	if err = archiveLineageCoordinate(files, coordinate); err != nil {
		return fmt.Errorf("rollover %s: check head %s: %w", command, coordinate.ConversationID, err)
	}
	return nil
}

func (r retainedRolloverIndex) checkLiveEntry(entry retainedRollover) error {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return checkRolloverLiveLocked(entry)
}

// publish checks every existing live intent before changing any hub map.
func (r *retainedRolloverIndex) publish() int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	rebuilt := 0
	if r.unknown != nil {
		hub.rolloverErrors, hub.rolloverScanErr = r.issues, r.unknown
		return rebuilt
	}
	// Recheck all live records before publishing any link: a later conflict
	// must also make already visited predecessors unavailable.
	for _, entry := range r.facts {
		v := entry.fact.View
		if r.issues[v.Predecessor.ConversationID] != nil || r.issues[v.Successor.ConversationID] != nil {
			continue
		}
		if err := checkRolloverLiveLocked(entry); err != nil {
			r.issue(err, v.Predecessor.ConversationID, v.Successor.ConversationID)
		}
	}
	r.propagatePredecessorIssues()
	for _, entry := range r.facts {
		fact := entry.fact
		id := fact.View.CommandID
		parent, child := fact.View.Predecessor.ConversationID, fact.View.Successor.ConversationID
		if r.issues[parent] != nil || r.issues[child] != nil {
			continue
		}
		if current := hub.rollovers[id]; current != nil {
			continue
		}
		start := fact.Start
		start.Writer = fact.View.Writer
		if hub.rollovers[id] == nil {
			hub.rolloverOrder = append(hub.rolloverOrder, id)
		}
		hub.rollovers[id] = &rolloverRecord{view: fact.View, start: start}
		hub.bootstraps[fact.View.Successor.ConversationID] = rolloverBootstrap{command: id, content: fact.View.Bootstrap}
		rebuilt++
	}
	hub.rolloverErrors = r.issues
	hub.rolloverScanErr = r.unknown
	return rebuilt
}

func checkRolloverLiveLocked(entry retainedRollover) error {
	v := entry.fact.View
	for id, current := range hub.rollovers {
		if current == nil {
			return fmt.Errorf("rollover: empty live record %s", id)
		}
		if id == v.CommandID {
			if current.view.Phase == "committed" && !reflect.DeepEqual(current.view, v) {
				return fmt.Errorf("rollover: live command %s differs from retained fact", id)
			}
			if current.view.Phase != "committed" && (current.pendingFact == nil || !reflect.DeepEqual(*current.pendingFact, entry.fact)) {
				return fmt.Errorf("rollover: pending command %s differs from retained fact", id)
			}
		} else if current.view.Predecessor.ConversationID == v.Predecessor.ConversationID || (current.view.Successor != nil && current.view.Successor.ConversationID == v.Successor.ConversationID) {
			return fmt.Errorf("rollover: live command %s conflicts with retained command %s", id, v.CommandID)
		}
	}
	return nil
}
