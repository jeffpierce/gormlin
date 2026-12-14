package message

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDelegatedConversationWakeAndOperatorTurnCannotMintNewGrant(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	revision := seam.ConfigRevisionInt(1)
	for _, ceiling := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject} {
		for _, source := range []string{"child_completion_inbox", "work_wake", "operator"} {
			t.Run(string(ceiling)+"/"+source, func(t *testing.T) {
				retained := &seam.OperatorGrantSnapshot{PrincipalID: "operator", ConversationID: "parent", StandingAgentID: "parent-agent",
					PermissionTier:    seam.ResolvedPermissionTier{Tier: ceiling, ConfigRevision: revision},
					PermissionCeiling: ceiling, WorkspaceRoot: root}
				a := Authority{
					readDelegatedGrant: func(_ context.Context, cmd seam.SendCommand) (*seam.OperatorGrantSnapshot, bool, error) {
						if cmd.ConversationID != "admitted-worker" {
							t.Fatalf("read wrong conversation: %v", cmd.ConversationID)
						}
						return retained.Clone(), true, nil
					},
					captureOperatorGrant: func(context.Context, seam.OperatorGrantSnapshot) (*seam.OperatorGrantSnapshot, error) {
						t.Fatal("a delegated turn requested a new grant")
						return nil, nil
					},
				}
				origin := &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "operator"}}}
				if source == "work_wake" {
					origin.Kind = "work"
					origin.Work = &seam.AcceptedWorkOrigin{OriginKind: "wake", Producer: seam.WorkProducerIdentity{PrincipalID: "operator"}}
				} else if source == "child_completion_inbox" {
					operator := false
					origin.InboxOperator = &operator
				}
				c := seam.SendCommand{ConversationID: "admitted-worker", StandingAgentID: "worker-agent", Origin: origin}
				workspace := seam.AcceptedWorkspace{Path: t.TempDir()}
				tier := seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: revision}
				grant, err := a.admitOperatorGrant(context.Background(), c, &tier, &workspace)
				if err != nil || grant == nil || grant.ConversationID != "parent" || tier.Tier != ceiling || workspace.Path != root {
					t.Fatalf("grant=%+v tier=%+v workspace=%+v err=%v", grant, tier, workspace, err)
				}
				if source == "work_wake" {
					// A stamped callback cannot override the conversation's
					// retained owner: the retained grant is the one used.
					c.OperatorGrant = retained.Clone()
					c.OperatorGrant.ConversationID = "different-parent"
					if got, err := a.admitOperatorGrant(context.Background(), c, &tier, &workspace); err != nil || got == nil || got.ConversationID != "parent" {
						t.Fatalf("stamped grant=%+v err=%v; want the retained parent grant", got, err)
					}
					c.OperatorGrant = nil
				}
				a.readDelegatedGrant = func(context.Context, seam.SendCommand) (*seam.OperatorGrantSnapshot, bool, error) {
					return nil, true, nil
				}
				if grant, err := a.admitOperatorGrant(context.Background(), c, &tier, &workspace); grant != nil || !errors.Is(err, errHelperGrantMissing) {
					t.Fatalf("unqualified child grant=%+v err=%v", grant, err)
				}
			})
		}
	}
}
