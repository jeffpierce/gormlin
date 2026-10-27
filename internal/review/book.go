package review

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reviewFolder holds one file per run: the run's review changesets (proposal,
// state, revert fields, run-effect journal, run-set captures). The folder is
// review-owned and deliberately not "jobs/", which the job listing scans.
const reviewFolder = "review"

type proposalRow struct {
	Seq           int64           `json:"seq"`
	Principal     string          `json:"principal_id"`
	RequestDigest string          `json:"request_digest"`
	OperationID   string          `json:"operation_id,omitempty"`
	ToolCallID    string          `json:"tool_call_id,omitempty"`
	Identity      json.RawMessage `json:"identity,omitempty"`
	OriginKind    string          `json:"origin_kind"`
	Proposal      Proposal        `json:"proposal"`
}

type actionRow struct {
	Task          string    `json:"task_id"`
	Command       string    `json:"command_id"`
	Principal     string    `json:"principal_id"`
	ProposalID    string    `json:"proposal_id"`
	RunID         string    `json:"run_id"`
	RequestDigest string    `json:"request_digest"`
	Action        string    `json:"action"`
	Request       string    `json:"request"`
	State         string    `json:"state"`
	Receipt       string    `json:"receipt"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type captureRow struct {
	Principal     string `json:"principal_id"`
	Command       string `json:"command_id"`
	RequestDigest string `json:"request_digest"`
	ProposalID    string `json:"proposal_id"`
	Receipt       string `json:"receipt"`
	RunID         string `json:"run_id"`
}

type runFile struct {
	Proposals []*proposalRow `json:"proposals"`
	Actions   []*actionRow   `json:"actions"`
	Captures  []*captureRow  `json:"captures,omitempty"`
}

// book is the review package's whole state: loaded once from the per-run files
// and then mutated only under mu, with every touched run rewritten before the
// mutating call returns.
type book struct {
	mu        sync.Mutex
	files     *filestore.Store
	log       *slog.Logger
	loaded    bool
	seq       int64
	proposals []*proposalRow
	actions   []*actionRow
	captures  []*captureRow
	dirty     map[string]struct{}
}

func newBook(files *filestore.Store, log *slog.Logger) *book {
	return &book{files: files, log: log, dirty: map[string]struct{}{}}
}

// with runs fn with the book locked and loaded; any run fn marked dirty is
// written before with returns, and a failed write is returned to the caller.
func (b *book) with(fn func() error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(); err != nil {
		return err
	}
	err := fn()
	if flushErr := b.flush(); flushErr != nil && err == nil {
		err = flushErr
	}
	return err
}

func (b *book) load() error {
	if b.loaded {
		return nil
	}
	names, err := b.files.List(reviewFolder, ".json")
	if err != nil {
		return err
	}
	for _, name := range names {
		var file runFile
		if err := b.files.ReadJSON(reviewFolder+"/"+name, &file); err != nil {
			return fmt.Errorf("review: run file %s is unreadable: %w", name, err)
		}
		for _, row := range file.Proposals {
			if err := row.Proposal.verifyOrigin(); err != nil {
				return fmt.Errorf("review: run file %s holds an invalid proposal: %w", name, err)
			}
			b.proposals = append(b.proposals, row)
			if row.Seq > b.seq {
				b.seq = row.Seq
			}
		}
		b.actions = append(b.actions, file.Actions...)
		b.captures = append(b.captures, file.Captures...)
	}
	sort.SliceStable(b.proposals, func(i, j int) bool { return b.proposals[i].Seq < b.proposals[j].Seq })
	sort.SliceStable(b.actions, func(i, j int) bool { return b.actions[i].CreatedAt.Before(b.actions[j].CreatedAt) })
	b.loaded = true
	b.log.Debug("review runs loaded", "module", "review", "files", len(names), "proposals", len(b.proposals), "actions", len(b.actions))
	return nil
}

func (b *book) flush() error {
	var first error
	for run := range b.dirty {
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
		if err := b.files.WriteJSON(reviewFolder+"/"+run+".json", file); err != nil {
			b.log.Error("review run file write failed", "module", "review", "run_id", run, "cause", err.Error())
			if first == nil {
				first = fmt.Errorf("review: retain run %s: %w", run, err)
			}
			continue
		}
		delete(b.dirty, run)
		b.log.Debug("review run file written", "module", "review", "run_id", run, "proposals", len(file.Proposals), "actions", len(file.Actions))
	}
	return first
}

// errNoRow keeps the not-found sentinel callers already match on.
var errNoRow = sql.ErrNoRows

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
		if c.Principal == principal && c.Command == command {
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
