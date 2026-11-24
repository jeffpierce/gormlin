package bridge

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStartupCancelReachesOwnedForegroundCommands(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}()
	owner, err := hostprocess.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, nil)
	authority, err := jobcontrol.New(jobcontrol.Options{
		Store: store, Sources: startupJobSource{}, Owner: owner,
		OutputStore: joboutput.NewStore(h, objects.Store{}, store, nil), Launcher: jobprocess.NewWithLogger(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := authority.Close(closeCtx); err != nil {
			t.Error(err)
		}
	}()

	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	desktop := seam.SurfaceEndpoint{EndpointID: "native", PrincipalID: "principal", HostID: "host"}
	remote := desktop
	remote.EndpointID = "lan"
	nativePage, lanPage := &startupPage{}, &startupJobViewerPage{}
	gate := AttachStartup(nativePage, StartupDeps{CommandJobs: authority, Endpoint: &desktop, Lanes: lanes})
	defer gate.Close()
	early := Deps{Jobs: authority, Endpoint: &remote, Lanes: lanes, Conversations: &startupChatStore{}, Journal: &startupJournalStub{}}
	ready := hostwire.HostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "incarnation", ChatOnly: true, Endpoint: &remote}
	viewer, err := NewStartupViewerSession(lanPage, early, ready)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Retire(context.Background())
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spec := seam.JobProcessSpec{Executable: exe, Args: []string{"-test.run=^TestStartupCancelCommandHelper$"},
		Env: []string{"SystemRoot=" + os.Getenv("SystemRoot"), "GORMLIN_STARTUP_CANCEL_HELPER=1"}}
	start := func(operation seam.OpaqueID) seam.JobTarget {
		t.Helper()
		producer := seam.JobProducer{Kind: "gui", PrincipalID: desktop.PrincipalID, HostID: desktop.HostID,
			ConversationID: "chat", StandingAgentID: "agent", OperationID: operation, ToolCallID: "exec",
			UsageAttemptID: "usage", ConfigRevision: seam.ConfigRevisionString("1")}
		admitted, err := authority.StartForeground(ctx, ctx, seam.JobStartIntent{Producer: producer}, spec,
			seam.JobForegroundIntent{Parent: startupJobParent(producer)})
		if err != nil {
			t.Fatal(err)
		}
		target := admitted.Job.JobTarget
		waitStartupJobState(t, ctx, store, target, seam.JobRunning)
		return target
	}
	first, second := start("first"), start("second")
	// Only unrelated publication is withheld. Cancel still runs while ordinary
	// ingress is paused for a reversible close, using the normal lifetime.
	gate.BeginReversibleClose()
	lanes.BeginReversibleClose()
	cancelFrom := func(page *startupPage, endpoint seam.SurfaceEndpoint, target seam.JobTarget, corr string) {
		t.Helper()
		page.invoke("command", rawEnvelope(t, SchemaJobsCancel, corr, map[string]any{
			"job_id": target.JobID, "command_id": corr, "actor": map[string]any{"endpoint": desktop},
		}))
		reply := waitReply(t, page, corr)
		action, _ := reply.Payload["action"].(map[string]any)
		receipt, _ := action["receipt"].(map[string]any)
		actor, _ := receipt["actor"].(map[string]any)
		actualEndpoint, _ := actor["endpoint"].(map[string]any)
		if reply.Schema != SchemaJobsCancel || receipt["job_id"] != string(target.JobID) ||
			receipt["job_attempt_id"] != string(target.JobAttemptID) || actualEndpoint["endpoint_id"] != string(endpoint.EndpointID) {
			t.Fatalf("cancel gave %#v", reply)
		}
		record := waitStartupJobState(t, ctx, store, target, seam.JobTerminal)
		if record.Outcome != seam.JobCancelled || record.Exit == nil || !record.Exit.GroupEmpty {
			t.Fatalf("cancel did not end the owned group: %+v", record)
		}
	}
	cancelFrom(nativePage, desktop, first, "native-cancel")
	lanPage.invoke("command", rawEnvelope(t, SchemaJobsCancel, "missing-target", map[string]any{"command_id": "missing-target"}))
	if reply := waitReply(t, &lanPage.startupPage, "missing-target"); reply.Schema != SchemaBridgeError ||
		reply.Payload["code"] != string(seam.CodeJobInvalid) {
		t.Fatalf("untargeted Cancel gave %#v", reply)
	}
	record, err := store.Get(ctx, second)
	if err != nil || record.State != seam.JobRunning || record.CancelRequested || record.Process == nil {
		t.Fatalf("the second job did not stay in running state: %+v, %v", record, err)
	}
	if observation := hostprocess.Observe(ctx, *record.Process); observation.State != string(seam.HostProcessAlive) {
		t.Fatalf("the second job's exact process did not stay live: %+v", observation)
	}
	cancelFrom(&lanPage.startupPage, remote, second, "lan-cancel")
	if gate.Depth() != 0 || viewer.ingress.Load().phase != viewerEarly {
		t.Fatal("cancel waited for full publication")
	}
}

type startupJobViewerPage struct{ startupPage }

func (*startupJobViewerPage) Close() error { return nil }

type startupJobSource struct{}

func (startupJobSource) QualifyJobProducer(_ context.Context, p seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	return p, startupJobParent(p), nil
}

func (startupJobSource) QualifyJobActor(_ context.Context, actor seam.JobControlActor) (seam.JobControlActor, error) {
	return actor, nil
}

func startupJobParent(p seam.JobProducer) seam.JobParent {
	return seam.JobParent{OperationID: p.OperationID, CommandID: p.OperationID, UsageAttemptID: p.UsageAttemptID,
		Conversation: seam.ConversationCoordinate{ConversationID: p.ConversationID, StandingAgentID: p.StandingAgentID},
		Binding:      seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: p.ConfigRevision}
}

func waitStartupJobState(t *testing.T, ctx context.Context, store *jobs.Store, target seam.JobTarget, state seam.JobState) seam.JobRecord {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		record, err := store.Get(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		if record.State == state {
			return record
		}
		if record.State == seam.JobTerminal {
			t.Fatalf("job ended before it reached %s: %+v", state, record)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("job %s did not reach %s: %+v", target.JobID, state, record)
		case <-tick.C:
		}
	}
}

// The real launcher runs only this child test, in its own contained job.
func TestStartupCancelCommandHelper(t *testing.T) {
	if os.Getenv("GORMLIN_STARTUP_CANCEL_HELPER") == "1" {
		time.Sleep(15 * time.Second)
	}
}
