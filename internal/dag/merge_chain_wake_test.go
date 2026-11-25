package dag_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	dagcore "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
)

type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) count(msg string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.buf.String(), `"msg":"`+msg+`"`)
}

func (l *syncLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type noStandingAgents struct{}

func (noStandingAgents) ReadStandingAgent(context.Context, seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return nil, nil
}
func (noStandingAgents) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

// acceptedTurn stands for the journal of the owner's accepted wake turn: the conversation, standing agent and the
// head the turn was dispatched at.
type acceptedTurn struct{ seam.Accepted }

func (a *acceptedTurn) ReadAcceptedToolCaller(context.Context, seam.LiveControlActor) (seam.Accepted, error) {
	return a.Accepted, nil
}
func (a *acceptedTurn) ValidateDAGReplayActor(context.Context, seam.LiveControlActor, seam.SurfaceEndpoint) error {
	return nil
}

// A fan-in conflict held by a real run wakes its submitting conversation through the real dagcontrol pass and
// the real conversation inbox; the woken owner reads the pair, resolves it with a real Git commit, and the task
// is ready for normal admission. The accepted-turn journal is the one stand-in: it names the owner's wake turn.
func TestFanInConflictWakesOwnerWhoResolvesIt(t *testing.T) {
	ctx := context.Background()
	chain := dagcore.NewMergeChain(t)
	logs := &syncLog{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default() // the tool handler logs through the default logger, as in the host
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	auth := config.NewAuthority(config.Config{}, nil)
	auth.SetStandingAgentEntries(noStandingAgents{})
	conv := conversation.NewStore(chain.Homes(), log)
	if err := conv.EnableTranscriptFiles(filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	conv.SetStandingAgentAuthority(auth)
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	conv.SetCurrentEndpoint(endpoint)
	created, err := conv.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	owner := created.Conversation
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
		CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	if err := chain.Bind(conv, auth, log, owner, endpoint.PrincipalID, binding); err != nil {
		t.Fatal(err)
	}
	msg := message.New(message.Config{})
	t.Cleanup(msg.Close)
	service, err := dagcontrol.New(ctx, dagcontrol.Config{Store: chain.Store, Conversations: conv, Messages: msg, Logger: log,
		RunChanges: func(func(string)) func() { return func() {} },
		MergeConflictWake: &dagcontrol.MergeConflictWakeConfig{Principal: endpoint.PrincipalID, ConfigRevision: func() uint64 { return 1 },
			OwnerTargets: goalruntime.NewTargetResolver(conv)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)

	// 1. The pass hands the held conflict to the owner's inbox and says so once, with the owner's identity.
	const handoff = "DAG merge conflict wake handed to owner"
	for deadline := time.Now().Add(20 * time.Second); logs.count(handoff) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no wake hand-off receipt; log:\n%s", logs.text())
		}
	}
	service.Close()
	for _, want := range []string{`"outcome":"pending"`, `"hold_id":"` + chain.Key.HoldID + `"`, `"owner_conversation_id":"` + string(owner.ConversationID) + `"`, `"task_id":"dependent"`} {
		if !strings.Contains(logs.text(), want) {
			t.Fatalf("hand-off receipt lacks %s; log:\n%s", want, logs.text())
		}
	}
	if n := logs.count(handoff); n != 1 {
		t.Fatalf("hand-off receipt written %d times for one pending wake", n)
	}
	items, err := conv.PrepareInboxStart(ctx, owner.ConversationID)
	if err != nil || len(items) != 1 {
		t.Fatalf("owner inbox after the wake: %+v, %v", items, err)
	}

	// 2. The owner's wake turn calls the tools. Its accepted head is behind the conversation's: still the owner.
	current, err := conv.ReadConversationCoordinate(ctx, owner.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	turn := &acceptedTurn{seam.Accepted{ConversationID: current.ConversationID, StandingAgentID: current.StandingAgentID,
		ConversationHeadID: "an-earlier-head", ExpectedConversationGeneration: current.Generation + 3}}
	handle := toolsdag.Handler(toolsdag.Config{Store: turn, Control: struct{ seam.DAGControl }{}, Lifetime: ctx,
		ReadConfig:     func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
		MergeConflicts: chain.Store, MergeOwnerTargets: goalruntime.NewTargetResolver(conv)})
	call := func(action, fields string) (tools.ToolResult, error) {
		origin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{PrincipalID: endpoint.PrincipalID}}}
		c := tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "wake-turn", AcceptedOrigin: origin,
			StandingAgentID: current.StandingAgentID, ConfigRevision: seam.ConfigRevisionInt(2), ToolCallID: "call-" + action})
		raw := `{"action":"` + action + `","run_id":"` + string(chain.Key.RunID) + `","task_id":"` + string(chain.Key.TaskID) + `","hold_id":"` + chain.Key.HoldID + `"` + fields + `}`
		return handle(c, tools.ToolCall{ID: "call-" + action, Arguments: json.RawMessage(raw)})
	}
	turn.ConversationID = "some-other-conversation"
	if _, err := call("merge_conflict_read", ""); err == nil || !strings.Contains(err.Error(), "merge_conflict_not_owner") {
		t.Fatalf("a conversation that does not own the run read the hold: %v", err)
	}
	turn.ConversationID = current.ConversationID
	read, err := call("merge_conflict_read", "")
	if err != nil {
		t.Fatalf("owner read: %v\n%s", err, logs.text())
	}
	var snapshot struct {
		Pair struct {
			Into string `json:"into_commit"`
			Tip  string `json:"predecessor_tip"`
		} `json:"pair"`
	}
	if err := json.Unmarshal([]byte(read.Content), &snapshot); err != nil || snapshot.Pair.Into == "" || snapshot.Pair.Tip == "" {
		t.Fatalf("owner read returned no pair: %s, %v", read.Content, err)
	}

	// 3. The owner resolves with a commit that contains both, and the task becomes ready.
	tree := chain.Git("rev-parse", snapshot.Pair.Into+"^{tree}")
	commit := chain.Git("commit-tree", tree, "-p", snapshot.Pair.Into, "-p", snapshot.Pair.Tip, "-m", "resolution")
	chain.Git("branch", "resolution", commit)
	resolved, err := call("merge_conflict_resolve", `,"into_commit":"`+snapshot.Pair.Into+`","predecessor_tip":"`+snapshot.Pair.Tip+`","resolution_commit":"`+commit+`"`)
	if err != nil {
		t.Fatalf("owner resolve: %v\n%s", err, logs.text())
	}
	var receipt dagcore.MergeResolutionReceipt
	if err := json.Unmarshal([]byte(resolved.Content), &receipt); err != nil || receipt.Outcome != "start_ready" || receipt.Start == "" {
		t.Fatalf("resolve receipt: %s, %v", resolved.Content, err)
	}
	if ids, err := chain.ReadyTaskIDs(); err != nil || len(ids) != 1 || ids[0] != chain.Key.TaskID {
		t.Fatalf("task is not ready for admission after the resolution: %v, %v", ids, err)
	}
	for _, want := range []string{"DAG merge conflict tool completed", "DAG merge conflict owner accepted after its head moved", "DAG dependency merge resolution recorded"} {
		if logs.count(want) == 0 {
			t.Fatalf("no %q line; log:\n%s", want, logs.text())
		}
	}
	if !strings.Contains(logs.text(), `"caller_head_id":"an-earlier-head"`) {
		t.Fatal("the owner's receipt does not say which head its turn was accepted at")
	}
	if n := logs.count("DAG merge conflict tool completed"); n != 2 {
		t.Fatalf("owner tool receipts = %d, want read and resolve", n)
	}
}
