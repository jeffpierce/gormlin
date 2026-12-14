package dag

import (
	"context"
	"log/slog"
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
	log             *slog.Logger // decision-point logger for the guard refusals this admission can raise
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
		return nil, admissionGuard(s.admissionLogger(ctx), "admission_busy", "This task is already being started, or its first start is not settled, so a second copy was not started.", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "original_attempt_id", preparedAdmissions.items[key].attempt)
	}
	count := 0
	for k := range preparedAdmissions.items {
		if k.root == root {
			count++
		}
	}
	if count >= maxPreparedAdmissionsPerRoot || len(preparedAdmissions.items) >= maxPreparedAdmissionsTotal {
		return nil, admissionGuard(s.admissionLogger(ctx), "admission_action_capacity", "Gormlin is still tracking too many unsettled starts, so this task was not started.", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "root_count", count, "total", len(preparedAdmissions.items))
	}
	a := &preparedAdmissionAction{log: s.admissionLogger(ctx), key: key, attempt: strings.Clone(string(attemptID)), command: strings.Clone(string(commandID)), use: use}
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
		return admissionGuard(a.log, "admission_action_capacity", "This task's workspace details are too large to track safely, so no workspace was started.", "run_id", a.key.run, "task_id", a.key.task, "attempt_id", a.attempt, "identity_bytes", n)
	}
	preparedAdmissions.Lock()
	defer preparedAdmissions.Unlock()
	if preparedAdmissions.items[a.key] != a || a.worktreeEntered {
		return admissionGuard(a.log, "admission_busy", "This task's workspace was already set up once, so a second one was not started.", "run_id", a.key.run, "task_id", a.key.task, "attempt_id", a.attempt)
	}
	rootBytes := 0
	for _, item := range preparedAdmissions.items {
		if item.key.root == a.key.root {
			rootBytes += item.gitBytes
		}
	}
	if n > maxAdmissionGitBytesPerRoot-rootBytes || n > maxAdmissionGitBytesTotal-preparedAdmissions.gitBytes {
		return admissionGuard(a.log, "admission_action_capacity", "Gormlin is still tracking too many unsettled workspaces, so no workspace was started.", "run_id", a.key.run, "task_id", a.key.task, "attempt_id", a.attempt, "identity_bytes", n, "root_bytes", rootBytes)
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

// checkPreparedAdmissionRun keeps recovery from inferring a task's outcome
// while its first start is still in flight. A held record whose durable
// attempt no longer names that exact admission is spent: the run file already
// settled it, so the record is disposed here (once) and recovery proceeds to
// the run's finished children. Keeping it made every pass refuse the whole run
// as admission_effect_unconfirmed, so saved child results never reached the
// run. An attempt that still names the admission is left pending: its child
// may exist, so no replacement is started for it.
func (s *Store) checkPreparedAdmissionRun(ctx context.Context, run *runDoc) error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	root, err := jobs.TryAuthorityID(ctx)
	if err != nil {
		return err
	}
	var spent []*preparedAdmissionAction
	var causes []string
	preparedAdmissions.Lock()
	for key, action := range preparedAdmissions.items {
		if key.root != root || key.run != string(run.RunID) {
			continue
		}
		if !action.held {
			preparedAdmissions.Unlock()
			return admissionGuardOnce(s.admissionLogger(ctx), run.RunID, seam.OpaqueID(key.task), "admission_busy", "The first start of this task is still in progress.", "attempt_id", action.attempt)
		}
		task, attempt := run.attempt(seam.OpaqueID(action.attempt))
		cause := "attempt_replaced"
		if task != nil && attempt != nil && string(task.ID) == key.task {
			switch {
			case attempt.AdmissionPending == nil:
				cause = "attempt_settled"
			case string(attempt.AdmissionPending.CommandID) != action.command:
				cause = "command_replaced"
			default:
				continue // the durable attempt still names this admission: hold only its task
			}
		}
		delete(preparedAdmissions.items, key)
		preparedAdmissions.gitBytes -= action.gitBytes
		spent = append(spent, action)
		causes = append(causes, cause)
	}
	preparedAdmissions.Unlock()
	for i, action := range spent {
		action.use.finish()
		s.admissionLogger(ctx).Info("DAG admission record released", "module", "dag", "run_id", action.key.run, "task_id", action.key.task,
			"attempt_id", action.attempt, "command_id", action.command, "cause", causes[i], "effect", "the durable run already settled this admission, so recovery continues without a second start")
	}
	return nil
}

// validActionID reports whether v is a usable identity: 1 to 512 bytes of valid UTF-8 with no NUL.
func validActionID(v string) bool {
	return len(v) > 0 && len(v) <= 512 && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}
