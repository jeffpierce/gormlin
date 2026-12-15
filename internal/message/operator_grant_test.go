package message

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestAcceptedHelperGrantKeepsTheParentCeilingAndWorkspace(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject} {
		t.Run(string(tier), func(t *testing.T) {
			root, childRoot := t.TempDir(), t.TempDir()
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			revision := seam.ConfigRevisionInt(1)
			grant := &seam.OperatorGrantSnapshot{
				PrincipalID: "operator", ConversationID: "parent", StandingAgentID: "parent-agent",
				PermissionTier:    seam.ResolvedPermissionTier{Tier: tier, ConfigRevision: revision},
				PermissionCeiling: tier, WorkspaceRoot: root,
			}
			a := Authority{workspaceRoot: childRoot}
			cmd := seam.SendCommand{ConversationID: "child", StandingAgentID: "child-agent", OperatorGrant: grant,
				Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "operator"}},
					Work: &seam.AcceptedWorkOrigin{OriginKind: "child", Producer: seam.WorkProducerIdentity{PrincipalID: "operator"}}}}
			resolved := seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: revision}
			workspace := seam.AcceptedWorkspace{ConversationID: "child", Path: childRoot}
			got, err := a.admitOperatorGrant(context.Background(), cmd, &resolved, &workspace)
			if err != nil || got == nil {
				t.Fatalf("got grant %+v: %v", got, err)
			}
			wantRoot, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			if resolved.Tier != tier || workspace.Path != wantRoot || got.ConversationID != "parent" || got.PermissionCeiling != tier {
				t.Fatalf("tier %v workspace %v grant %+v", resolved, workspace, got)
			}
			reg := tools.NewRegistry()
			calls := 0
			for _, family := range []string{"fs", "exec"} {
				reg.RegisterRich(tools.ToolDefinition{Name: family, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
					calls++
					return tools.TextResult("ran"), nil
				})
			}
			toolCtx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
				OperationID: "child-operation", ConfigRevision: revision,
				PermissionTier: resolved, WorkspaceRoot: workspace.Path, OperatorGrant: got,
				CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil },
			})
			check := func(name, arguments string, shouldRefuse bool) {
				t.Helper()
				result, err := reg.Run(toolCtx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Name: name, Arguments: json.RawMessage(arguments)})
				if err != nil || result.IsError != shouldRefuse || shouldRefuse && !strings.Contains(result.Content, "TIER-DENIED") {
					t.Fatalf("%s %s: %+v %v (should_refuse=%v)", name, arguments, result, err, shouldRefuse)
				}
			}
			check("fs", `{"action":"write","path":"allowed.txt","content":"fake"}`, tier == seam.PermissionTierPlan)
			outside, _ := json.Marshal(filepath.Join(childRoot, "escape.txt"))
			check("fs", `{"action":"write","path":`+string(outside)+`,"content":"fake"}`, true)
			if tier == seam.PermissionTierPlan {
				check("exec", `{"action":"run","command":"echo fake"}`, true)
			}
			wantCalls := 0
			if tier == seam.PermissionTierProject {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatalf("reached %d handlers; want %d", calls, wantCalls)
			}
			cmd.OperatorGrant = got
			cmd.ConversationID = "grandchild"
			resolved.Tier = seam.PermissionTierFull
			next, err := a.admitOperatorGrant(context.Background(), cmd, &resolved, &workspace)
			if err != nil || next.PermissionCeiling != tier || next.ConversationID != "parent" || resolved.Tier != tier {
				t.Fatalf("grandchild grant=%+v tier=%v err=%v", next, resolved.Tier, err)
			}
			if len(next.WorkerConstraints) != 2 || next.WorkerConstraints[0].ConversationID != "child" ||
				next.WorkerConstraints[1].ConversationID != "grandchild" || next.WorkerConstraints[0].Ceiling != tier {
				t.Fatalf("descendant discarded a prior worker ceiling: %+v", next.WorkerConstraints)
			}
			got.PermissionCeiling = seam.PermissionTierFull
			if grant.PermissionCeiling != tier {
				t.Fatal("admission mutated the original grant")
			}
		})
	}
}

func TestRevokedHelperDoesNotReachProviderAdapter(t *testing.T) {
	checks := 0
	a := Authority{checkOperatorGrant: func(_ context.Context, got *seam.OperatorGrantSnapshot) error {
		checks++
		if got.PrincipalID != "operator" {
			t.Fatalf("checked the wrong grant: %+v", got)
		}
		return errors.New("originating grant revoked")
	}}
	job := &dispatchJob{op: &opState{operatorGrant: &seam.OperatorGrantSnapshot{PrincipalID: "operator"}}}
	// A nil adapter would panic if the refusal reached the provider boundary.
	outcome, err := a.dispatchObservedModel(context.Background(), job, nil, seam.DispatchRequest{}, nil)
	if err == nil || outcome.Started == nil || *outcome.Started || outcome.Failure == nil || checks != 1 {
		t.Fatalf("dispatch outcome %+v, check count %d, error %v", outcome, checks, err)
	}
}

func TestWidenedChildConfigCannotEscapeRetainedWorktree(t *testing.T) {
	original := t.TempDir()
	worktree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	revision := seam.ConfigRevisionInt(1)
	tier := seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: revision}
	project := seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, ConfigRevision: revision}
	grant := &seam.OperatorGrantSnapshot{PrincipalID: "operator", ConversationID: "parent", StandingAgentID: "parent-agent",
		PermissionTier: project, PermissionCeiling: seam.PermissionTierProject, WorkspaceRoot: original, ExecutionWorkspaceRoot: worktree}
	cmd := seam.SendCommand{ConversationID: "worker", StandingAgentID: "worker-agent", OperatorGrant: grant,
		Origin: &seam.AcceptedOrigin{Work: &seam.AcceptedWorkOrigin{OriginKind: "child", Producer: seam.WorkProducerIdentity{
			Kind: seam.DAGRunWorkProducerKind, PrincipalID: "operator"}}}}
	workspace := seam.AcceptedWorkspace{Path: original}
	a := Authority{}
	got, err := a.admitOperatorGrant(context.Background(), cmd, &tier, &workspace)
	if err != nil || got == nil || workspace.Path != worktree || workspace.Source != "operation" ||
		got.WorkspaceRoot != original || tier.Tier != seam.PermissionTierProject {
		t.Fatalf("worktree lost: tier=%+v workspace=%+v grant=%+v err=%v", tier, workspace, got, err)
	}
}

func TestUnqualifiedRetainedChildCannotReceiveFreshGrant(t *testing.T) {
	a := Authority{captureOperatorGrant: func(context.Context, seam.OperatorGrantSnapshot) (*seam.OperatorGrantSnapshot, error) {
		t.Fatal("the recorder tried to mint a fresh grant for old work")
		return nil, nil
	}}
	cmd := seam.SendCommand{Origin: &seam.AcceptedOrigin{Work: &seam.AcceptedWorkOrigin{OriginKind: "child",
		Producer: seam.WorkProducerIdentity{PrincipalID: "operator"}}}}
	tier := seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: seam.ConfigRevisionInt(2)}
	workspace := seam.AcceptedWorkspace{}
	grant, err := a.admitOperatorGrant(context.Background(), cmd, &tier, &workspace)
	if grant != nil || !errors.Is(err, errHelperGrantMissing) {
		t.Fatalf("got grant %+v: %v", grant, err)
	}
}
