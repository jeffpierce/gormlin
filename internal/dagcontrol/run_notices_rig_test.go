package dagcontrol_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// rigHolds is the DAG service, which the rig opens after the tools.
type rigHolds struct{ r *turnRig }

func (h rigHolds) WaitForRuling(ctx context.Context, id seam.DAGWorkerIdentity, request seam.DAGHoldRequest) (seam.DAGHoldWaitReply, error) {
	return h.r.service.WaitForRuling(ctx, id, request)
}

// submitFromMain has the agent itself start the run: a turn in its Main calls
// the dag tool, so the run has an orchestrating agent to tell things to. before,
// when set, runs while that turn is on its way to the call.
func (r *turnRig) submitFromMain(before func(), keys ...string) seam.OpaqueID {
	r.t.Helper()
	gate := make(chan struct{})
	r.parent = r.newMain()
	var tasks []map[string]any
	for _, key := range keys {
		tasks = append(tasks, map[string]any{"key": key, "title": "Task " + key, "standing_agent_id": seam.StandingAgentID, "instructions": "BRIEF " + key + ". Do the work.", "depends_on": []string{}})
	}
	args, _ := json.Marshal(map[string]any{"action": "spec_submit", "title": "notice fixture", "tasks": tasks})
	r.provider.mu.Lock()
	r.provider.script["parent"] = append([]reply{{wait: gate, calls: []seam.ToolCall{call("dag", string(args))}}}, r.provider.script["parent"]...)
	r.provider.mu.Unlock()
	if _, err := r.messages.SubmitInbox(r.ctx, seam.InboxSubmit{AttachmentCoordinate: r.parent, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("BRIEF parent. Start the run."),
		Mode: "accumulate", RouteModel: &r.route.RouteModelIntent}); err != nil {
		r.t.Fatal(err)
	}
	r.until("the submitting turn", func() bool { return len(r.provider.seen("parent")) == 1 })
	if before != nil {
		before()
	}
	close(gate)
	var id seam.OpaqueID
	r.until("the submitted run", func() bool {
		runs, _, err := r.store.ScanRuns(r.ctx, 0, 10)
		if err == nil && len(runs) == 1 {
			id = runs[0].RunID
		}
		return id != ""
	})
	return id
}

// inFolder gives the agents full access, which starting a run needs, and their folder.
func inFolder(dir string) rigOption {
	return func(r *turnRig) { r.tier, r.workspace = seam.PermissionTierFull, dir }
}

func (r *turnRig) newMain() seam.AttachmentCoordinate {
	r.t.Helper()
	created, err := r.conversations.NewConversation(r.ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint}})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err = r.conversations.SelectAgentRoute(r.ctx, seam.SelectAgentRouteCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint},
		StandingAgentID: seam.StandingAgentID, ConversationID: created.Conversation.ConversationID}); err != nil {
		r.t.Fatal(err)
	}
	return seam.AttachmentCoordinate{Endpoint: r.endpoint, AttachmentID: created.Attachment.AttachmentID, AttachmentRevision: created.Attachment.Revision, ConversationID: created.Conversation.ConversationID}
}

// refuseInbox makes the inbox queue file unwritable, as a locked file does.
func (r *turnRig) refuseInbox() (allow func()) {
	r.t.Helper()
	path := filepath.Join(r.root, "context", "inbox_queue.jsonl")
	_ = os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		r.t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *turnRig) logged(parts ...string) (out []string) {
line:
	for _, line := range strings.Split(r.logs.String(), "\n") {
		for _, part := range parts {
			if !strings.Contains(line, part) {
				continue line
			}
		}
		out = append(out, line)
	}
	return out
}

// noticesRead are the notices whose text reached the model of a conversation.
func (r *turnRig) noticesRead(conversation seam.OpaqueID, text string) (out []string) {
	r.provider.mu.Lock()
	defer r.provider.mu.Unlock()
	for _, turn := range r.provider.turns {
		if turn.conversation == conversation && strings.Contains(turn.input, text) {
			out = append(out, turn.input)
		}
	}
	return out
}

func (r *turnRig) wantNotice(text string, parts ...string) {
	r.t.Helper()
	r.until("the notice "+text, func() bool { return len(r.noticesRead(r.parent.ConversationID, text)) > 0 })
	time.Sleep(200 * time.Millisecond) // a second one would follow at once
	got := r.noticesRead(r.parent.ConversationID, text)
	if len(got) != 1 || strings.Count(got[0], text) != 1 {
		r.t.Fatalf("want the notice once, got %d: %q", len(got), got)
	}
	for _, part := range parts {
		if !strings.Contains(got[0], part) {
			r.t.Errorf("notice does not say %q:\n%s", part, got[0])
		}
	}
}

func (r *turnRig) control(id seam.OpaqueID, key string, action seam.DAGTaskAction) (seam.DAGMutation, error) {
	return r.service.ControlDAG(r.ctx, seam.DAGTaskCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), Action: action, RunID: id, TaskID: r.task(id, key).TaskID})
}

// repository is the workspace of the rig's agents. Its checkout fails while
// filter.fail.smudge is a failing command.
func repository(t *testing.T) (dir string, git func(args ...string) string) {
	t.Helper()
	hostgittest.Isolate(t, t.TempDir())
	dir = t.TempDir()
	git = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("config", "core.autocrlf", "false")
	git("config", "--global", "filter.fail.clean", "cat")
	git("config", "--global", "filter.fail.smudge", "cat")
	git("config", "--global", "filter.fail.required", "true")
	for name, body := range map[string]string{"f.txt": "x\n", ".gitattributes": "f.txt filter=fail\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "f.txt", ".gitattributes")
	git("commit", "-q", "-m", "base")
	return dir, git
}

func (r *turnRig) qualifyRoute(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
	metadata, err := config.RouteModelMetadata(r.configuration.Current().Config, r.route.RouteModelIntent)
	if err != nil {
		r.t.Error(err)
	}
	return *r.route, metadata, nil
}
