package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each DAG run keeps its review changesets (proposal, state, revert fields,
// run-effect journal, run-set captures) in jobs/<run_id>.review, a sidecar of
// the run's job file, so archiving or deleting the run carries them along.

type proposalRow struct {
	Seq         int64           `json:"seq"`
	Principal   string          `json:"principal_id"`
	OperationID string          `json:"operation_id,omitempty"`
	ToolCallID  string          `json:"tool_call_id,omitempty"`
	Identity    json.RawMessage `json:"identity,omitempty"`
	OriginKind  string          `json:"origin_kind"`
	Proposal    Proposal        `json:"proposal"`
}

type actionRow struct {
	Task       string    `json:"task_id"`
	Command    string    `json:"command_id"`
	Principal  string    `json:"principal_id"`
	ProposalID string    `json:"proposal_id"`
	RunID      string    `json:"run_id"`
	Action     string    `json:"action"`
	Request    string    `json:"request"`
	State      string    `json:"state"`
	Receipt    string    `json:"receipt"`
	Error      string    `json:"error,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type captureRow struct {
	Principal  string `json:"principal_id"`
	Command    string `json:"command_id"`
	ProposalID string `json:"proposal_id"`
	Receipt    string `json:"receipt"`
	RunID      string `json:"run_id"`
}

type runFile struct {
	Proposals []*proposalRow `json:"proposals"`
	Actions   []*actionRow   `json:"actions"`
	Captures  []*captureRow  `json:"captures,omitempty"`
}

// book is the review package's whole state: the active runs' review sidecars,
// kept in step by sync and mutated only under mu, with every touched run
// rewritten before the mutating call returns.
type book struct {
	mu        sync.Mutex
	jobs      *jobfiles.Store
	log       *slog.Logger
	runs      map[string]struct{}
	seq       int64
	proposals []*proposalRow
	actions   []*actionRow
	captures  []*captureRow
	dirty     map[string]struct{}
	// changes counts runs written, attempted, loaded or let go (ReviewChanges);
	// written counts review files written under the current lock, published
	// as a DAG job's sidecar change once the lock is released.
	changes uint64
	written int
	pushes  reviewPushes // the runs to push once the lock is released (state_push.go)
}

func newBook(jobs *jobfiles.Store, log *slog.Logger) *book {
	return &book{jobs: jobs, log: log, dirty: map[string]struct{}{}, runs: map[string]struct{}{}}
}

// with runs fn with the book locked and in step with the active folder; any
// run fn marked dirty is written before with returns, and a failed write is
// returned to the caller.
func (b *book) with(fn func() error) error {
	b.mu.Lock()
	defer b.unlock()
	if err := b.sync(); err != nil {
		return err
	}
	err := fn()
	if flushErr := b.flush(); flushErr != nil && err == nil {
		err = flushErr
	}
	return err
}

// sync follows envelope membership, resolving review sidecars in either home.
// A partial move must not hide a still-active review or recreate its sidecar.
func (b *book) sync() error {
	listed, err := b.jobs.ListSidecars(jobfiles.ReviewExt)
	if err != nil {
		return err
	}
	onDisk := make(map[string]struct{}, len(listed))
	for _, run := range listed {
		onDisk[run] = struct{}{}
	}
	for run := range b.runs {
		if _, ok := onDisk[run]; !ok {
			b.evict(run)
		}
	}
	loaded := 0
	for _, run := range listed {
		if _, ok := b.runs[run]; ok {
			continue
		}
		if err := b.loadRun(run); err != nil {
			return err
		}
		loaded++
	}
	if loaded > 0 {
		sort.SliceStable(b.proposals, func(i, j int) bool { return b.proposals[i].Seq < b.proposals[j].Seq })
		sort.SliceStable(b.actions, func(i, j int) bool { return b.actions[i].CreatedAt.Before(b.actions[j].CreatedAt) })
		b.log.Debug("review runs loaded", "module", "review", "loaded", loaded, "proposals", len(b.proposals), "actions", len(b.actions))
	}
	return nil
}

func (b *book) loadRun(run string) error {
	var file runFile
	if err := b.jobs.ReadSidecar(run, jobfiles.ReviewExt, &file); err != nil {
		return fmt.Errorf("review: run %s review file is unreadable: %w", run, err)
	}
	for _, row := range file.Proposals {
		if err := row.Proposal.verifyOrigin(); err != nil {
			return fmt.Errorf("review: run %s holds an invalid proposal: %w", run, err)
		}
	}
	for _, row := range file.Proposals {
		if row.Proposal.Worktree != nil && row.Proposal.State == "conflict" {
			row.Proposal.State = "failed"
			row.Proposal.Revision++
			b.dirty[run] = struct{}{}
		}
		// Listing order is process-local. Archived rows may carry reused old sequences.
		b.seq++
		row.Seq = b.seq
		b.proposals = append(b.proposals, row)
	}
	b.actions = append(b.actions, file.Actions...)
	b.captures = append(b.captures, file.Captures...)
	// Loaded sidecars have no live feedback wake in this process. Reopen only
	// this run's targets; existing live actions in other runs stay untouched.
	for _, action := range file.Actions {
		if action.Action == "request_changes" && action.State == "queued" {
			if err := b.interruptFeedbackActionLocked(action, "Feedback was restored without its live inbox. Its outcome is unknown; inspect the conversation before requesting changes again."); err != nil {
				b.evict(run)
				return err
			}
		}
	}

	b.runs[run] = struct{}{}
	b.changed(run)
	return nil
}

// evict drops a run's rows from memory once its sidecar left the active folder.
func (b *book) evict(run string) {
	b.proposals = slices.DeleteFunc(b.proposals, func(p *proposalRow) bool { return string(p.Proposal.RunID) == run })
	b.actions = slices.DeleteFunc(b.actions, func(a *actionRow) bool { return a.RunID == run })
	b.captures = slices.DeleteFunc(b.captures, func(c *captureRow) bool { return c.RunID == run })
	delete(b.runs, run)
	delete(b.dirty, run)
	b.changed(run)
	b.log.Debug("review run left the active folder", "module", "review", "run_id", run)
}

func (b *book) flush() error {
	var first error
	for run := range b.dirty {
		// The run's rows in memory changed whether or not the write below lands.
		b.changed(run)
		file := runFile{Proposals: []*proposalRow{}, Actions: []*actionRow{}}
		for _, p := range b.proposals {
			if string(p.Proposal.RunID) == run {
				file.Proposals = append(file.Proposals, p)
			}
		}
		for _, a := range b.actions {
			if a.RunID == run {
				file.Actions = append(file.Actions, a)
			}
		}
		for _, c := range b.captures {
			if c.RunID == run {
				file.Captures = append(file.Captures, c)
			}
		}
		if err := b.jobs.WriteSidecar(run, jobfiles.ReviewExt, file); err != nil {
			b.log.Error("review run sidecar write failed", "module", "review", "run_id", run, "cause", err.Error(), "effect", "review run not retained")
			if first == nil {
				first = fmt.Errorf("review: retain run %s: %w", run, err)
			}
			continue
		}
		delete(b.dirty, run)
		b.runs[run] = struct{}{}
		b.written++
		b.log.Debug("review run sidecar written", "module", "review", "run_id", run, "proposals", len(file.Proposals), "actions", len(file.Actions))
	}
	return first
}

// errNotFound reports that the requested proposal, run or action is not in the book.
var errNotFound = errors.New("review: not found")

func (b *book) addProposal(row *proposalRow) {
	b.seq++
	row.Seq = b.seq
	b.proposals = append(b.proposals, row)
	b.dirty[string(row.Proposal.RunID)] = struct{}{}
}

func (b *book) addAction(a actionRow) (*actionRow, error) {
	p, err := b.proposal(a.ProposalID, "")
	if err != nil {
		return nil, fmt.Errorf("review: action names no retained proposal: %w", err)
	}
	a.RunID = string(p.Proposal.RunID)
	if a.Receipt == "" {
		a.Receipt = "{}"
	}
	now := time.Now().UTC()
	a.CreatedAt, a.UpdatedAt = now, now
	b.actions = append(b.actions, &a)
	b.dirty[a.RunID] = struct{}{}
	return &a, nil
}

// setAction settles an action; an empty receipt keeps the retained one.
func (b *book) setAction(a *actionRow, state, receipt, cause string) {
	a.State, a.Error, a.UpdatedAt = state, cause, time.Now().UTC()
	if receipt != "" {
		a.Receipt = receipt
	}
	b.dirty[a.RunID] = struct{}{}
}

// move changes a proposal's state and bumps its revision.
func (b *book) move(p *proposalRow, state string) {
	p.Proposal.State = state
	p.Proposal.Revision++
	b.dirty[string(p.Proposal.RunID)] = struct{}{}
	b.log.Debug("review proposal state", "module", "review", "proposal_id", p.Proposal.ID, "state", state, "revision", p.Proposal.Revision)
}

func (b *book) addCapture(c captureRow) {
	b.captures = append(b.captures, &c)
	b.dirty[c.RunID] = struct{}{}
}

func (b *book) capture(principal, command string) *captureRow {
	for _, c := range b.captures {
		if c.Command == command {
			return c
		}
	}
	return nil
}

func (b *book) identity(p *proposalRow) (seam.DAGWorkerIdentity, error) {
	var id seam.DAGWorkerIdentity
	if json.Unmarshal(p.Identity, &id) != nil {
		return id, errors.New("review: retained proposing identity is invalid")
	}
	return id, nil
}

// dropAction removes an action that was admitted but whose delivery failed.
func (b *book) dropAction(task string) {
	for i, a := range b.actions {
		if a.Task == task {
			b.actions = append(b.actions[:i], b.actions[i+1:]...)
			b.dirty[a.RunID] = struct{}{}
			return
		}
	}
}
