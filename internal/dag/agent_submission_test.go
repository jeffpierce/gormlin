package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
)

// Protect the accepted tool -> shared run/child authority wire. Provider
// acceptance/tool.started rows are controlled fixtures, not an operator pass.
func TestAgentJobsSubmissionWithoutLiveAttachment(t *testing.T) {
	for _, kind := range []string{"local-gui", "work"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			l, err := ledger.Open(ctx, filepath.Join(root, "agent-jobs.db"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if _, _, err = l.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			state, bindingID := canaryProviderState(t)
			seed := config.Defaults().WithDataRoot(root)
			seed.Providers = &state
			authority, err := config.OpenAuthority(ctx, l, seed, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer authority.Close()
			conversations := conversation.NewStore(l, nil)
			route, err := conversations.EnsureStandingRoute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			endpoint, err := conversations.OpenEndpoint(ctx, "agent-jobs-host")
			if err != nil {
				t.Fatal(err)
			}
			defer conversations.CloseEndpoint(ctx, endpoint)
			cfg, err := authority.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			selected, err := config.WorkBindingIntentFor(cfg.Config, bindingID)
			if err != nil {
				t.Fatal(err)
			}
			accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "agent-jobs-operation", ConfigRevision: seam.ConfigRevisionInt(int64(cfg.Revision))},
				CommandID: "agent-jobs-command", StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID,
				ConversationHeadID: route.Target.HeadID, ExpectedConversationGeneration: route.Target.Generation,
				MessageID: "agent-jobs-message", State: seam.AcceptanceAccepted, ReceiptID: "agent-jobs-receipt",
				SelectedBinding: seam.BindingCoordinate{ModelBindingID: bindingID, AccountID: selected.AccountID, RouteInstanceID: selected.RouteInstanceID,
					RouteTypeID: selected.RouteTypeID, RouteGeneration: state.RouteGenerations[string(selected.RouteInstanceID)], VendorModelID: selected.VendorModelID, ExecutionMode: selected.ExecutionMode}}
			origin := seam.AcceptedOrigin{Kind: kind, AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: route.Target.ConversationID}}
			if kind == "local-gui" {
				opened, openErr := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "agent-jobs-open", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
				if openErr != nil {
					t.Fatal(openErr)
				}
				origin.AttachmentCoordinate = seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID}
			} else {
				origin.Work = &seam.AcceptedWorkOrigin{WorkOriginID: "source-work", OriginOperationID: "source-origin-operation", InvocationID: "source-invocation",
					Producer: seam.WorkProducerIdentity{Kind: "message.dispatch", ResourceID: "source-producer", PrincipalID: endpoint.PrincipalID, StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID}}
			}
			seedAgentCaller(t, l, conversations, accepted, origin)
			if kind == "local-gui" {
				if err = conversations.CloseEndpoint(ctx, endpoint); err != nil {
					t.Fatal(err)
				}
				endpoint, err = conversations.OpenEndpoint(ctx, "agent-jobs-current-host")
				if err != nil {
					t.Fatal(err)
				}
				defer conversations.CloseEndpoint(ctx, endpoint)
			}
			store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx})
			if err != nil {
				t.Fatal(err)
			}
			reg := tools.NewRegistry()
			readConfig := authority.Read
			reg.RegisterRich(toolsdag.Definition(), toolsdag.Handler(toolsdag.Config{Lifetime: ctx, Store: conversations, Control: store, Endpoint: endpoint,
				ReadConfig: func(ctx context.Context) (config.Snapshot, error) { return readConfig(ctx) }}))
			ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: accepted.OperationID, ConfigRevision: accepted.ConfigRevision, StandingAgentID: accepted.StandingAgentID, AcceptedOrigin: &origin})
			arguments, _ := json.Marshal(map[string]any{"action": "spec_submit", "title": "Jobs graph", "tasks": []map[string]any{
				{"key": "a", "standing_agent_id": route.Target.StandingAgentID, "instructions": "A", "depends_on": []string{}},
				{"key": "b", "standing_agent_id": route.Target.StandingAgentID, "instructions": "B", "depends_on": []string{}},
				{"key": "c", "standing_agent_id": route.Target.StandingAgentID, "instructions": "Join", "depends_on": []string{"a", "b"}},
			}})
			result, err := reg.Run(ctx, tools.ToolCall{ID: "agent-jobs-tool", Name: "dag", Arguments: arguments})
			if err != nil || result.IsError {
				t.Fatalf("agent submit: %+v %v", result, err)
			}
			var mutation seam.DAGMutation
			if err = json.Unmarshal([]byte(result.Content), &mutation); err != nil || mutation.Disposition != "created" {
				t.Fatalf("mutation = %+v %v", mutation, err)
			}
			if kind == "work" {
				// The submission is already committed while no worker attempt exists.
				// Goal boundary observation must see this exact selected caller now.
				tx, txErr := l.BeginWrite(ctx)
				if txErr != nil {
					t.Fatal(txErr)
				}
				goalTarget, _ := json.Marshal(seam.ConversationCoordinate{ConversationID: route.Target.ConversationID, StandingAgentID: route.Target.StandingAgentID, HeadID: route.Target.HeadID, Generation: route.Target.Generation})
				stamp := time.Now().UTC().Format(time.RFC3339Nano)
				_, txErr = tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,blocker_json,revision,created_at,updated_at)
					VALUES(?,?,?,?,?,'active','',7,?,?)`, "selected-goal", string(endpoint.PrincipalID), string(route.Target.StandingAgentID), string(goalTarget), `{}`, stamp, stamp)
				if txErr == nil {
					_, txErr = tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?)`,
						"selected-goal-command", strings.Repeat("a", 64), "selected-goal", "selected-goal-receipt", `{}`, stamp)
				}
				if txErr == nil {
					_, txErr = tx.Exec(ctx, `INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES(?,7,?,'{}','active',?)`, "selected-goal", "selected-goal-command", stamp)
				}
				if txErr == nil {
					_, txErr = tx.Exec(ctx, `INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at)
						VALUES(?,?,?,?,?,?,'primary','','','{}',?)`, string(accepted.OperationID), "selected-goal", 7, string(endpoint.PrincipalID), string(route.Target.StandingAgentID), string(route.Target.ConversationID), stamp)
				}
				if txErr != nil {
					_ = tx.Rollback()
					t.Fatal(txErr)
				}
				if txErr = tx.Commit(); txErr != nil {
					t.Fatal(txErr)
				}
				productive, readErr := store.ReadGoalDAGRuns(ctx, seam.GoalDAGRunQuery{GoalID: "selected-goal", PrincipalID: endpoint.PrincipalID,
					StandingAgentID: route.Target.StandingAgentID, TargetConversationIDs: []seam.OpaqueID{route.Target.ConversationID}})
				if readErr != nil || len(productive) != 1 || productive[0].RunID != mutation.RunID || productive[0].GoalRevision != 7 || productive[0].CallerOperationID != accepted.OperationID {
					t.Fatalf("pre-provider Goal Jobs observation = %+v, err=%v", productive, readErr)
				}
				var attempts int
				check, checkErr := l.BeginRead(ctx)
				if checkErr != nil {
					t.Fatal(checkErr)
				}
				txErr = check.QueryRow(ctx, `SELECT COUNT(*) FROM dag_attempts WHERE run_id=?`, string(mutation.RunID)).Scan(&attempts)
				_ = check.Close()
				if txErr != nil || attempts != 0 {
					t.Fatalf("worker attempts before observation = %d, err=%v", attempts, txErr)
				}
				workerConv, convErr := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "delegated-worker-conversation", Endpoint: endpoint},
					StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "delegated worker"})
				if convErr != nil {
					t.Fatal(convErr)
				}
				workerAccepted := accepted
				workerAccepted.OperationID, workerAccepted.CommandID = "delegated-jobs-operation", "delegated-jobs-command"
				workerAccepted.ConversationID, workerAccepted.ConversationHeadID = workerConv.Conversation.ConversationID, workerConv.Conversation.HeadID
				workerAccepted.ExpectedConversationGeneration = workerConv.Conversation.Generation
				workerAccepted.StandingAgentID = "delegated-worker-agent"
				workerAccepted.MessageID, workerAccepted.ReceiptID = "delegated-jobs-message", "delegated-jobs-receipt"
				workerOrigin := seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
					WorkOriginID: "delegated-worker-origin", OriginOperationID: "delegated-origin-operation", InvocationID: "delegated-invocation",
					Producer: seam.WorkProducerIdentity{Kind: "message.dispatch", ResourceID: "delegated-parent", PrincipalID: endpoint.PrincipalID,
						StandingAgentID: workerAccepted.StandingAgentID, ConversationID: workerConv.Conversation.ConversationID}}}
				workerOrigin.ConversationID = workerConv.Conversation.ConversationID
				seedAgentCaller(t, l, conversations, workerAccepted, workerOrigin)
				delegatedOrigin := "delegated-goal-origin"
				tx, txErr = l.BeginWrite(ctx)
				if txErr != nil {
					t.Fatal(txErr)
				}
				stamp = time.Now().UTC().Format(time.RFC3339Nano)
				_, txErr = tx.Exec(ctx, `INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at)
				VALUES(?, 'selected-goal', 7, ?, 'outstanding', ?)`, delegatedOrigin, string(accepted.OperationID), stamp)
				if txErr == nil {
					_, txErr = tx.Exec(ctx, `INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at)
					VALUES(?, 'selected-goal', 7, ?, ?, ?, 'delegated', ?, ?, '{}', ?)`, string(workerAccepted.OperationID), string(endpoint.PrincipalID),
						string(route.Target.StandingAgentID), string(workerConv.Conversation.ConversationID), string(accepted.OperationID), delegatedOrigin, stamp)
				}
				if txErr == nil {
					_, txErr = tx.Exec(ctx, `INSERT INTO dag_runs(run_id,sequence,principal_id,endpoint_json,attachment_id,attachment_revision,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,parent_binding_json,definition_digest,definition_json,title,state,revision,command_id,command_digest,created_at,caller_operation_id,caller_tool_call_id,caller_request_digest)
					VALUES('delegated-run',1000,?,'{}',NULL,0,?,?,?,?,? ,?, '{}','nested Jobs','pending',1,'delegated-run-command',?, ?,?,?,?)`, string(endpoint.PrincipalID),
						string(workerConv.Conversation.ConversationID), string(workerAccepted.StandingAgentID), string(workerConv.Conversation.HeadID), workerConv.Conversation.Generation,
						`{}`, strings.Repeat("b", 64), strings.Repeat("c", 64), stamp, string(workerAccepted.OperationID), "agent-jobs-tool", strings.Repeat("d", 64))
				}
				if txErr != nil {
					_ = tx.Rollback()
					t.Fatal(txErr)
				}
				if txErr = tx.Commit(); txErr != nil {
					t.Fatal(txErr)
				}
				productive, readErr = store.ReadGoalDAGRuns(ctx, seam.GoalDAGRunQuery{GoalID: "selected-goal", PrincipalID: endpoint.PrincipalID,
					StandingAgentID: route.Target.StandingAgentID, TargetConversationIDs: []seam.OpaqueID{route.Target.ConversationID}})
				if readErr != nil || len(productive) != 2 || productive[1].RunID != "delegated-run" || productive[1].CallerStandingAgentID != workerAccepted.StandingAgentID {
					t.Fatalf("delegated-worker Jobs observation outside primary target chain = %+v, err=%v", productive, readErr)
				}
			}
			view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: mutation.RunID})
			if err != nil || view.Run == nil || len(view.Run.Tasks) != 3 {
				t.Fatalf("shared Jobs surface = %+v %v", view, err)
			}
			for _, task := range view.Run.Tasks {
				if task.Spec.ModelBindingID != bindingID || task.Spec.StandingAgentID != route.Target.StandingAgentID {
					t.Fatalf("task selection changed: %+v", task.Spec)
				}
			}
			if n, err := store.Advance(ctx, mutation.RunID, 3); err != nil || n != 2 {
				t.Fatalf("only dependency roots should be admitted: %d %v", n, err)
			}
			// A committed exact replay must survive unavailable current config.
			readConfig = func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, errors.New("offline") }
			replayed, err := reg.Run(ctx, tools.ToolCall{ID: "agent-jobs-tool", Name: "dag", Arguments: arguments})
			var replay seam.DAGMutation
			_ = json.Unmarshal([]byte(replayed.Content), &replay)
			if err != nil || replayed.IsError || !replay.Replayed || replay.RunID != mutation.RunID {
				t.Fatalf("exact replay = %+v %v", replayed, err)
			}
			changed := strings.Replace(string(arguments), `"instructions":"A"`, `"instructions":"Changed A"`, 1)
			conflict, err := reg.Run(ctx, tools.ToolCall{ID: "agent-jobs-tool", Name: "dag", Arguments: json.RawMessage(changed)})
			if err != nil || !conflict.IsError || !strings.Contains(conflict.Content, string(seam.CodeDAGConflict)) {
				t.Fatalf("changed tool-call replay was not refused: %+v %v", conflict, err)
			}
			checkAgentRunSource(t, l, mutation.RunID, accepted.OperationID)
		})
	}
}

func seedAgentCaller(t *testing.T, l *ledger.Ledger, conversations *conversation.Store, accepted seam.Accepted, origin seam.AcceptedOrigin) {
	t.Helper()
	ctx := context.Background()
	a, _ := json.Marshal(accepted)
	o, _ := json.Marshal(struct {
		Origin   seam.AcceptedOrigin  `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{origin, origin.Endpoint})
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at) VALUES(?,?,?,?,?,'{}',?,?,'accepted',1,?)`, string(accepted.OperationID), string(accepted.CommandID), string(accepted.ConversationID), string(accepted.ConversationHeadID), accepted.ExpectedConversationGeneration, string(a), string(o), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	event := seam.StreamEvent{EventType: seam.StreamToolStarted, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "agent-jobs-tool", Name: "dag"}}}}}
	payload, _ := json.Marshal(event)
	if _, err = conversations.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: accepted.ConversationID}, OperationID: accepted.OperationID, SchemaVersion: seam.SchemaStreamEvent, EventKey: "agent-jobs-tool-start", Payload: payload}); err != nil {
		t.Fatal(err)
	}
}

func checkAgentRunSource(t *testing.T, l *ledger.Ledger, run, operation seam.OpaqueID) {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var attachment sql.NullString
	var op, call, digest string
	if err = tx.QueryRow(context.Background(), `SELECT attachment_id,caller_operation_id,caller_tool_call_id,caller_request_digest FROM dag_runs WHERE run_id=?`, string(run)).Scan(&attachment, &op, &call, &digest); err != nil || attachment.Valid || op != string(operation) || call != "agent-jobs-tool" || len(digest) != 64 {
		t.Fatalf("agent provenance: attachment=%+v op=%q call=%q digest=%q err=%v", attachment, op, call, digest, err)
	}
	rows, err := tx.Query(context.Background(), "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("Jobs schema has a foreign-key violation")
	}
}
