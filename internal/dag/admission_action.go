package dag

import (
	"context"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Prepared admission evidence is process-local and bounded. A held entry is
// never evicted merely because recovery read it or the caller went away.
const maxPreparedAdmissionsPerRoot = 256
const maxPreparedAdmissionsTotal = 4096
const maxAdmissionGitIdentityBytes = 256 << 10
const maxAdmissionGitBytesPerRoot = 16 << 20
const maxAdmissionGitBytesTotal = 64 << 20

type preparedAdmissionKey struct{ root, run, task string }
type admissionGitIdentity struct{ repo, ref, commit, path, branch string }
type preparedAdmissionAction struct {
	key             preparedAdmissionKey
	attempt         string
	command         string
	use             *deletionGuardUse
	selection       conversation.PreparedAgentFailureSelection
	entered         bool
	returned        bool
	failed          bool
	unresolved      bool
	worktreeEntered bool
	gitIdentity     admissionGitIdentity
	gitBytes        int
	held            bool
}

var preparedAdmissions = struct {
	sync.Mutex
	items    map[preparedAdmissionKey]*preparedAdmissionAction
	gitBytes int
}{items: make(map[preparedAdmissionKey]*preparedAdmissionAction)}

// beginPreparedAdmission books the exact Jobs wrapper and its bounded slot
// before worktree provisioning. A capacity refusal has no worktree effect.
func (s *Store) beginPreparedAdmission(ctx context.Context, runID, taskID, attemptID, commandID seam.OpaqueID) (*preparedAdmissionAction, error) {
	for _, id := range []seam.OpaqueID{runID, taskID, attemptID, commandID} {
		if !validActionID(string(id)) {
			return nil, invalid("admission_action_scope", "The exact admission identity is unavailable.")
		}
	}
	jobs, err := s.jobs()
	if err != nil {
		return nil, err
	}
	use, err := s.admissionUses.begin("admission_closing", "DAG admission is closing; retry later.")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			use.finish()
		}
	}()
	if err = use.retainForAdmission(ctx, jobs); err != nil {
		return nil, err
	}
	root, err := jobs.TryAuthorityID(ctx)
	if err != nil {
		return nil, err
	}
	key := preparedAdmissionKey{root: root, run: strings.Clone(string(runID)), task: strings.Clone(string(taskID))}
	preparedAdmissions.Lock()
	defer preparedAdmissions.Unlock()
	if preparedAdmissions.items[key] != nil {
		return nil, held("admission_busy", "Check the original task attempt before starting another.")
	}
	count := 0
	for k := range preparedAdmissions.items {
		if k.root == root {
			count++
		}
	}
	if count >= maxPreparedAdmissionsPerRoot || len(preparedAdmissions.items) >= maxPreparedAdmissionsTotal {
		return nil, held("admission_action_capacity", "Admission recovery capacity is full; this task was not started.")
	}
	a := &preparedAdmissionAction{key: key, attempt: strings.Clone(string(attemptID)), command: strings.Clone(string(commandID)), use: use}
	preparedAdmissions.items[key] = a
	keep = true
	return a, nil
}

func (a *preparedAdmissionAction) enter() { a.entered = true }
func (a *preparedAdmissionAction) returnedFromChild(err error) {
	a.returned, a.failed = true, err != nil
}
func (a *preparedAdmissionAction) beginWorktree(repo, ref, commit, path, branch string) error {
	n := len(repo) + len(ref) + len(commit) + len(path) + len(branch)
	if n > maxAdmissionGitIdentityBytes {
		return held("admission_action_capacity", "Worktree recovery identity exceeds the available limit; no worktree was started.")
	}
	preparedAdmissions.Lock()
	defer preparedAdmissions.Unlock()
	if preparedAdmissions.items[a.key] != a || a.worktreeEntered {
		return held("admission_busy", "The original worktree admission is unavailable.")
	}
	rootBytes := 0
	for _, item := range preparedAdmissions.items {
		if item.key.root == a.key.root {
			rootBytes += item.gitBytes
		}
	}
	if n > maxAdmissionGitBytesPerRoot-rootBytes || n > maxAdmissionGitBytesTotal-preparedAdmissions.gitBytes {
		return held("admission_action_capacity", "Worktree recovery capacity is full; no worktree was started.")
	}
	a.gitIdentity = admissionGitIdentity{strings.Clone(repo), strings.Clone(ref), strings.Clone(commit), strings.Clone(path), strings.Clone(branch)}
	a.gitBytes = n
	preparedAdmissions.gitBytes += n
	a.worktreeEntered, a.unresolved = true, true
	return nil
}
func (a *preparedAdmissionAction) beginReservation() { a.unresolved = true }
func (a *preparedAdmissionAction) noReservation() {
	if !a.worktreeEntered {
		a.unresolved = false
	}
}
func (a *preparedAdmissionAction) handoffComplete() { a.unresolved = false }

// An interrupted entered admission retains its original use. A returned
// selected preparation retains its bounded summary for actual recovery reads.
func (a *preparedAdmissionAction) finish() {
	prior := recover()
	keep := a.unresolved || (a.entered && (!a.returned || a.failed))
	preparedAdmissions.Lock()
	if keep {
		a.held = true
	} else if preparedAdmissions.items[a.key] == a {
		delete(preparedAdmissions.items, a.key)
		preparedAdmissions.gitBytes -= a.gitBytes
	}
	preparedAdmissions.Unlock()
	if !keep {
		a.use.finish()
	}
	if prior != nil {
		panic(prior)
	}
}

// preparedAdmissionEvidence never resolves an action and does not permit a
// retry. Missing, in-flight or mismatched original evidence remains unknown.
func (s *Store) preparedAdmissionEvidence(ctx context.Context, runID, taskID, attemptID, commandID seam.OpaqueID) (conversation.PreparedAgentRecovery, bool) {
	jobs, err := s.jobs()
	if err != nil {
		return conversation.PreparedAgentRecovery{}, false
	}
	root, err := jobs.TryAuthorityID(ctx)
	if err != nil {
		return conversation.PreparedAgentRecovery{}, false
	}
	key := preparedAdmissionKey{root: root, run: string(runID), task: string(taskID)}
	preparedAdmissions.Lock()
	a := preparedAdmissions.items[key]
	if a == nil || !a.held || !a.returned || a.attempt != string(attemptID) || a.command != string(commandID) {
		preparedAdmissions.Unlock()
		return conversation.PreparedAgentRecovery{}, false
	}
	preparedAdmissions.Unlock()
	return a.selection.Snapshot()
}

// A peer recovery must not infer absence from a run snapshot while an action
// is still active or its worktree effect predates the retained attempt.
func (s *Store) checkPreparedAdmissionRun(ctx context.Context, run *runDoc) error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	root, err := jobs.TryAuthorityID(ctx)
	if err != nil {
		return err
	}
	preparedAdmissions.Lock()
	defer preparedAdmissions.Unlock()
	for key, action := range preparedAdmissions.items {
		if key.root != root || key.run != string(run.RunID) {
			continue
		}
		if !action.held {
			return held("admission_busy", "The original attempt is still starting. Gormlin will check it again.")
		}
		task, attempt := run.attempt(seam.OpaqueID(action.attempt))
		if task == nil || string(task.ID) != key.task || attempt == nil || attempt.AdmissionPending == nil || string(attempt.AdmissionPending.CommandID) != action.command {
			return held("admission_effect_unconfirmed", "Check whether the original worktree was created or the attempt started. No replacement was started.")
		}
	}
	return nil
}

// validActionID reports whether v is a usable identity: 1 to 512 bytes of valid UTF-8 with no NUL.
func validActionID(v string) bool {
	return len(v) > 0 && len(v) <= 512 && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}
