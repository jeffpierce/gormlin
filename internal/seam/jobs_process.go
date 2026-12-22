package seam

import (
	"context"
	"time"
)

// JobProcessSpec is resolved by the exec runtime/environment/workspace owner.
// It is host-only: Env can contain secrets and must never be serialized or logged.
// Args excludes argv[0]. No adapter adds shell quoting or a shell invocation.
type JobProcessSpec struct {
	Executable string
	Args       []string
	Env        []string
	Workdir    string
	// WindowsCommandLine bypasses CRT argv quoting for a resolved cmd.exe
	// shell command. Empty uses Args. This is a launch input, not a record.
	WindowsCommandLine string `json:"-"`
	// Confinement is the OS confinement the launcher applies while it creates
	// the child; empty means none. Only Windows confines this way.
	Confinement ChildConfinement
	// WindowsEnvironment is the process security environment ConfineProject
	// starts the child in. Release closes it.
	WindowsEnvironment uintptr `json:"-"`
	// Job names the job this launch belongs to; the job authority sets it.
	Job JobTarget `json:"-"`
	// OnLaunchThread creates the process on a thread whose kernel restrictions
	// the child inherits (Linux). Nil creates it directly.
	OnLaunchThread func(func()) `json:"-"`
	// BeforeLaunch rechecks the host-admitted action immediately before process
	// creation. It is never persisted or recovered; recovery cannot relaunch jobs.
	BeforeLaunch func(context.Context) error `json:"-"`
	// OnStarted records the launch once the process exists: its pid and job.
	OnStarted func(context.Context, int, JobTarget) `json:"-"`
	// Release removes launch-scoped resources (the sandbox temp folder). The
	// authority calls it once, after the process group has ended.
	Release func()
	// TempDir is the folder Release removes, recorded so a restart can free it.
	TempDir string
}

// JobOperatorGrantRefusedBeforeLaunch means the host proved no command was started.
const JobOperatorGrantRefusedBeforeLaunch = "operator_grant_refused_before_launch"

type JobOutputSource string

const (
	JobStdout JobOutputSource = "stdout"
	JobStderr JobOutputSource = "stderr"
)

// JobOutputSink must return promptly without disk, DB or other external waits.
// Bytes are valid only during the call. The job authority copies them into its
// bounded queue or records coverage loss; the process adapter never persists.
// Calls can arrive concurrently from stdout and stderr. The authority assigns
// their single observation sequence, not an invented cross-pipe execution order.
type JobOutputSink func(JobOutputSource, []byte)

// JobProcessExit separates root exit, whole-group exit and pipe observation.
// Exit code alone cannot establish success: kill-on-close can yield code zero.
// Cancellation/shutdown intent is retained separately by the job authority.
type JobProcessExit struct {
	RootExited          bool      `json:"root_exited"`
	RootExitCode        *int64    `json:"root_exit_code,omitempty"`
	GroupEmpty          bool      `json:"group_empty"`
	OutputDrainComplete bool      `json:"output_drain_complete"`
	ObservedAt          time.Time `json:"observed_at"`
	// Escaped* name descendants that left the job ("pid:image"): started by a
	// member but never in the job object, so its accounting cannot see them
	// (Windows; gormlin_bugs:537). GroupEmpty is set only once they ended too.
	// Killed ended after this job's termination; Survived did not.
	EscapedSeen     []string `json:"escaped_seen,omitempty"`
	EscapedKilled   []string `json:"escaped_killed,omitempty"`
	EscapedSurvived []string `json:"escaped_survived,omitempty"`
	// Notice explains a program of the job that Windows could not start and that
	// says too little, or nothing, itself. Empty when there was none.
	Notice string `json:"notice,omitempty"`
}

const JobPipeDrainTimeout = 2 * time.Second

// JobProcessLauncher creates an OS-contained process before it can execute.
// Start checks ctx before creation. Once created, cancellation of ctx never
// terminates the process: explicit control or authority shutdown owns lifetime.
// If a process may have launched, return its owned handle even alongside an
// error. A nil process on error means no process was created by this call.
// Unsupported containment rejects before execution; no PID-tree fallback.
type JobProcessLauncher interface {
	Start(context.Context, JobProcessSpec, JobOutputSink) (JobProcess, error)
}

// JobProcess belongs to one command-job attempt, never to a numeric PID lookup.
// Windows uses creation-time Job Object membership and a non-inheritable
// kill-on-last-close handle. External service-launched processes are outside
// that containment boundary and must not be claimed as observed descendants.
type JobProcess interface {
	// Identity is the exact root OS incarnation, retained while its handle lives.
	Identity() HostProcessIdentity
	// Terminate requests termination of the owned group; nil is request
	// acceptance only. It does not wait for process exit or pipe drain.
	Terminate(context.Context) error
	// Wait observes root exit AND group empty, then allows at most
	// JobPipeDrainTimeout for pipe drain. Root exit alone starts no deadline.
	// Repeated/concurrent calls return the same final observation. Cancelling
	// a wait context stops only that wait, never the process or observer.
	// A group-empty result guarantees all output callbacks are quiescent. An
	// observation error while the group may be live does not: record cleanup
	// intent and Close before finalizing output capture in that case.
	Wait(context.Context) (JobProcessExit, error)
	// Close releases only owned resources. While live this deliberately kills
	// the owned group. The caller must first record shutdown/cleanup intent;
	// Close is never a way to manufacture a successful terminal observation.
	// It must unblock owned pipe readers and be safe to repeat/concurrently call.
	// An unresolved Close retains owned handles for a later retry; callers retain
	// their operation/capacity/temp resources. ObserveJobCleanup can add newer
	// exact-handle proof without changing Wait or implying output was drained.
	Close() error
}
