package message

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/exec"
)

const backgroundReleaseEnv = "GORMLIN_BACKGROUND_MOVE_RELEASE"

// TestBackgroundMoveHelperProcess is the command the tests run: this test
// binary, hidden, waiting for a release file the test writes, then exiting 0.
func TestBackgroundMoveHelperProcess(t *testing.T) {
	release := os.Getenv(backgroundReleaseEnv)
	if release == "" {
		return
	}
	fmt.Println("background-move-started")
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(release); err == nil {
			fmt.Println("background-move-finished")
			os.Exit(0)
		}
	}
	os.Exit(3)
}

// backgroundRig is one turn in its tool round, over the production jobs,
// process, output and exec authorities. Only the in-memory live-control journal
// and the job source qualification are stand-ins.
type backgroundRig struct {
	t        *testing.T
	logs     *syncBuffer
	dir      string
	release  string
	store    *jobs.Store
	jobs     *jobcontrol.Authority
	a        *Authority
	v        *liveInvocation
	turnCtx  context.Context
	endpoint seam.SurfaceEndpoint
	actor    seam.LiveControlActor
	started  time.Time
	returned chan tools.ToolResult
}

func newBackgroundRig(t *testing.T) *backgroundRig {
	t.Helper()
	if testing.Short() {
		t.Skip("launches a real child process")
	}
	r := &backgroundRig{t: t, logs: &syncBuffer{}, dir: t.TempDir(), returned: make(chan tools.ToolResult, 1)}
	log := slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	h, err := homes.Open(filepath.Join(r.dir, "home"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	r.endpoint = seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"}
	r.actor = seam.LiveControlActor{PrincipalID: "principal", Endpoint: &r.endpoint}
	parent := seam.JobParent{OperationID: "op-1", CommandID: "accepted", ReceiptID: "receipt", UsageAttemptID: "attempt-1",
		Conversation: seam.ConversationCoordinate{ConversationID: "conv-1", StandingAgentID: "agent:prime:main", HeadID: "head", Generation: 1},
		Binding:      seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionString("7")}
	r.store = jobs.NewStore(h, log)
	r.jobs, err = jobcontrol.New(jobcontrol.Options{Store: r.store, OutputStore: joboutput.NewStore(h, objects.Store{}, r.store, log),
		Launcher: jobprocess.NewWithLogger(log), Owner: seam.HostProcessIdentity{MachineID: "machine", PID: uint32(os.Getpid()), CreationToken: "test"}, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	r.jobs.Sources = backgroundSources{parent: parent}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = r.jobs.Close(ctx)
	})
	r.release = filepath.Join(r.dir, "release")
	t.Setenv(backgroundReleaseEnv, r.release)
	t.Cleanup(func() { _ = os.WriteFile(r.release, []byte("go"), 0o600) })

	turnCtx, stopTurn := context.WithCancel(context.Background())
	t.Cleanup(stopTurn)
	r.turnCtx = turnCtx
	r.a = &Authority{log: log, inFlight: map[seam.OpaqueID]*opState{}}
	op := &opState{operationID: "op-1", cancelFunc: stopTurn}
	target := seam.LiveControlTarget{PrincipalID: "principal", OperationID: "op-1", TraceID: "trace", AcceptedCommandID: "accepted",
		AcceptedReceiptID: "receipt", Conversation: parent.Conversation, MessageID: "message", MessageGeneration: 1,
		UsageAttemptID: "attempt-1", BootEpoch: "boot", RegistrationID: "registration", ControlGeneration: 3,
		Host: &seam.LiveHostState{Phase: "host_tool_round"}}
	r.v = &liveInvocation{authority: r.a, op: op, target: target, finished: make(chan struct{}), ordinary: true}
	r.a.inFlight["op-1"] = op
	r.a.live = &liveControlOwner{store: &backgroundJournal{}, foreground: r.jobs, jobs: r.jobs, invocations: map[seam.OpaqueID]*liveInvocation{"op-1": r.v}}
	return r
}

// startExec runs the model's foreground exec through the production handler.
func (r *backgroundRig) startExec(timeoutSeconds int) {
	self, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	handler := exec.HandlerWithJobs(nil, exec.Table{}, nil, nil, r.jobs)
	origin := &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: r.endpoint, AttachmentID: "attachment", ConversationID: "conv-1"}, Kind: "gui"}
	callCtx := tools.WithExecutionContext(r.turnCtx, tools.ExecutionContext{OperationID: "op-1", UsageAttemptID: "attempt-1",
		ConfigRevision: seam.ConfigRevisionString("7"), ToolCallID: "call-1", AcceptedOrigin: origin, StandingAgentID: "agent:prime:main", WorkspaceRoot: r.dir})
	args, _ := json.Marshal(exec.Params{Command: self, Args: []string{"-test.run=^TestBackgroundMoveHelperProcess$"}, Workdir: r.dir, TimeoutSeconds: timeoutSeconds})
	r.started = time.Now()
	go func() {
		result, runErr := handler(callCtx, tools.ToolCall{ID: "call-1", Name: "exec", Arguments: args})
		if runErr != nil {
			result = tools.ToolResult{Content: "error: " + runErr.Error(), IsError: true}
		}
		r.returned <- result
	}()
}

// waitingCommand returns the turn's target once its command waits and has printed.
func (r *backgroundRig) waitingCommand() seam.LiveControlTarget {
	var queried seam.LiveControlTarget
	var err error
	waitFor(r.t, "a foreground waiter", func() bool {
		queried, err = r.a.QueryLiveControl(context.Background(), r.actor, "op-1")
		return err == nil && len(queried.ForegroundWaiters) == 1
	})
	waitFor(r.t, "the command's first output", func() bool {
		return strings.Contains(r.output(queried.ForegroundWaiters[0].JobTarget), "background-move-started")
	})
	return queried
}

func (r *backgroundRig) toolResult(within time.Duration) (tools.ToolResult, map[string]any) {
	select {
	case result := <-r.returned:
		var wire map[string]any
		_ = json.Unmarshal([]byte(result.Content), &wire)
		return result, wire
	case <-time.After(within):
		r.t.Fatalf("the tool call did not return within %s", within)
	}
	return tools.ToolResult{}, nil
}

func (r *backgroundRig) status(target seam.JobTarget) seam.JobStatus {
	status, err := r.jobs.Status(context.Background(), seam.JobControlActor{Endpoint: r.endpoint}, target)
	if err != nil {
		r.t.Fatal(err)
	}
	return status
}

func (r *backgroundRig) output(target seam.JobTarget) string {
	page, err := r.jobs.Output(context.Background(), seam.JobControlActor{Endpoint: r.endpoint}, seam.JobOutputQuery{JobTarget: target, MaxBytes: seam.JobOutputQueryBytes})
	if err != nil {
		return ""
	}
	var out strings.Builder
	for _, part := range page.Parts {
		out.Write(part.Data)
	}
	return out.String()
}

// finish ends the live invocation and logs the receipts worth reading.
func (r *backgroundRig) finish() {
	close(r.v.finished)
	r.a.live.controlWG.Wait()
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "foreground") || strings.Contains(line, "job result") || strings.Contains(line, "background move") {
			r.t.Log(line)
		}
	}
}

func waitFor(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if ready() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func enrolledPublication(resultID seam.OpaqueID) *seam.JobResultPublication {
	return &seam.JobResultPublication{ResultID: resultID, ReceiptID: "publication", CreatedAt: time.Now().UTC(),
		Wake: seam.WakeAdmission{SchemaVersion: seam.WakeAdmissionSchema, WorkOriginID: "wake", CommandID: seam.OpaqueID(resultID),
			OperationID: "wake-op", TraceID: "wake-trace", ReceiptID: "wake-receipt", ProducerRevision: 1, WakeSequence: 1,
			Frame: seam.FrameCoordinate{FrameID: "frame", ConversationID: "conv-1", ConversationSequence: 9}}}
}

// backgroundSources qualifies the test's one accepted operation.
type backgroundSources struct{ parent seam.JobParent }

func (s backgroundSources) QualifyJobProducer(_ context.Context, p seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	return p, s.parent, nil
}
func (backgroundSources) QualifyJobActor(_ context.Context, actor seam.JobControlActor) (seam.JobControlActor, error) {
	return actor, nil
}

// backgroundJournal is an in-memory live-control journal: it records the
// command and its settlement and qualifies the target it is given.
type backgroundJournal struct {
	seam.LiveControlStore
	mu       sync.Mutex
	finished map[seam.OpaqueID]seam.LiveControlResult
}

func (j *backgroundJournal) Qualify(_ context.Context, _ seam.LiveControlActor, target seam.LiveControlTarget) (seam.LiveControlTarget, error) {
	return target, nil
}
func (j *backgroundJournal) Begin(_ context.Context, r seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	return seam.LiveControlCommand{CommandID: r.CommandID, Action: r.Action, Actor: r.Actor, Target: r.Target, Waiter: r.Waiter, State: seam.LiveControlIntentRecorded}, nil
}
func (j *backgroundJournal) Reserve(_ context.Context, _ seam.LiveControlActor, id seam.OpaqueID, target seam.LiveControlTarget) (seam.LiveControlReservation, error) {
	return seam.LiveControlReservation{CommandID: id, Target: target, State: seam.LiveControlEffectReserved}, nil
}
func (j *backgroundJournal) BeforeEffect(context.Context, seam.LiveControlActor, seam.OpaqueID, seam.LiveControlTarget) error {
	return nil
}
func (j *backgroundJournal) Finish(_ context.Context, _ seam.LiveControlActor, id seam.OpaqueID, result seam.LiveControlResult) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.finished == nil {
		j.finished = map[seam.OpaqueID]seam.LiveControlResult{}
	}
	j.finished[id] = result
	return nil
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
