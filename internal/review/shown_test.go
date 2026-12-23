package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type shownNames struct{}

func (shownNames) ReadDAGAgents(_ context.Context, ids []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error) {
	return 1, []seam.DAGAgentSummary{{StandingAgentID: ids[0], DisplayName: "Prime"}}, nil
}

type shownSink struct{ opened int }

func (s *shownSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicReviewShown {
		s.opened++
	}
}

func shownHost(t *testing.T, f *worktreeFixture) (*Host, *shownSink) {
	t.Helper()
	f.store.UseAgentNames(shownNames{})
	sink := &shownSink{}
	f.store.SetStateChangeSink(sink)
	host, err := NewHostWithCoAuthors(f.ctx, f.store, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = host.Load(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	return host, sink
}

func query(t *testing.T, host *Host, q seam.ReviewQuery) seam.ReviewReply {
	t.Helper()
	reply, err := host.Query(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, q)
	if err != nil {
		t.Fatalf("%+v: %v", q, err)
	}
	return reply
}

// A range of several hundred files opens in the pane: the index, then one
// file's lines. The checkout is not read, so what it holds now is not shown.
func TestShowCommitRange(t *testing.T) {
	f := newWorktreeFixture(t)
	const many = 400
	for i := range many {
		f.write(f.repo, fmt.Sprintf("file-%03d.txt", i), fmt.Sprintf("content %d\n", i))
	}
	f.write(f.repo, "large.txt", strings.Repeat("large line\n", MaxFileBytes/11+1))
	f.write(f.repo, "picture.bin", "a\x00b")
	f.git(f.repo, "rm", "--quiet", "--", "shared.txt")
	f.git(f.repo, "add", "--", "file-*.txt", "large.txt", "picture.bin")
	f.git(f.repo, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "many files")
	f.write(f.repo, "file-007.txt", "edited since\n")
	before := f.git(f.repo, "status", "--porcelain")

	host, sink := shownHost(t, f)
	view, err := f.store.Show(f.ctx, f.repo, "prime", ShowRequest{Intent: "See it", FromCommit: "HEAD~1", ToCommit: "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	named := query(t, host, seam.ReviewQuery{Action: "shown"}).Proposal
	if sink.opened != 1 || named == nil || named.ID != view.ID || named.RunID != view.RunID || len(named.Files) != 0 {
		t.Fatalf("opened %d times, pane told to open %+v", sink.opened, named)
	}
	index := query(t, host, seam.ReviewQuery{Action: "proposal", ProposalID: view.ID}).Proposal
	if index.State != seam.ReviewShown || index.NeedsPerson || index.AgentDisplayName != "Prime" || len(index.Files) != many+3 {
		t.Fatalf("index state=%s needs=%v agent=%q files=%d", index.State, index.NeedsPerson, index.AgentDisplayName, len(index.Files))
	}
	for _, file := range index.Files {
		switch file.Path {
		case "large.txt":
			if !file.TooLarge || file.Size <= MaxFileBytes {
				t.Errorf("%+v", file)
			}
		case "picture.bin":
			if !file.Binary || file.Size != 3 {
				t.Errorf("%+v", file)
			}
		case "shared.txt":
			if file.Disposition != seam.ReviewDeleted || file.Removed != 2 {
				t.Errorf("%+v", file)
			}
		default:
			if file.Disposition != seam.ReviewAdded || file.Added != 1 {
				t.Errorf("%+v", file)
			}
		}
	}
	diff := query(t, host, seam.ReviewQuery{Action: "file", ProposalID: view.ID, Path: "file-007.txt"}).Diff
	if len(diff.Lines) != 2 || diff.Lines[1].Text != "content 7" {
		t.Fatalf("diff %+v", diff)
	}
	if list := query(t, host, seam.ReviewQuery{Action: "list", RunID: view.RunID}); len(list.Proposals) != 1 {
		t.Fatalf("listed %d", len(list.Proposals))
	}
	if after := f.git(f.repo, "status", "--porcelain"); after != before {
		t.Fatalf("the checkout changed: %q", after)
	}
	if _, err := f.store.Show(f.ctx, f.repo, "prime", ShowRequest{Intent: "x", FromCommit: "HEAD", ToCommit: "--output=x"}); err == nil {
		t.Fatal("an option was taken for a commit")
	}
}

// An agent in its own conversation proposes a change: it holds the path it
// named and not another edit in the same checkout, opens in the pane under
// the agent's name, is still there after a restart, and lands.
func TestConversationPublishesAChange(t *testing.T) {
	f := newWorktreeFixture(t)
	host, sink := shownHost(t, f)
	f.write(f.repo, "mine.txt", "mine\n")
	f.write(f.repo, "shared.txt", "someone else's edit\n")
	id := seam.DAGWorkerIdentity{OperationID: "op", ToolCallID: "call", StandingAgentID: "prime",
		Origin: seam.AcceptedOrigin{Kind: "page", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conversation"}}}
	p, err := f.store.Publish(f.ctx, id, f.repo, PublishRequest{Intent: "Add mine", Paths: []string{"mine.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	named := query(t, host, seam.ReviewQuery{Action: "shown"}).Proposal
	if sink.opened != 1 || named == nil || named.ID != p.ID {
		t.Fatalf("opened %d times, pane told to open %+v", sink.opened, named)
	}
	view := query(t, host, seam.ReviewQuery{Action: "list", RunID: named.RunID}).Proposals[0]
	if view.AgentDisplayName != "Prime" || view.TaskID != "" || !view.NeedsPerson || len(view.Files) != 1 || view.Files[0].Path != "mine.txt" {
		t.Fatalf("proposed change %+v", view)
	}

	reopened := NewStore(nil, nil, quiet())
	reopened.book = newBook(f.store.book.jobs, quiet())
	reopened.book.files = f.store.book.files
	again, err := NewHostWithCoAuthors(f.ctx, reopened, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = again.Load(); err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if named := query(t, again, seam.ReviewQuery{Action: "shown"}).Proposal; named == nil || named.ID != p.ID {
		t.Fatalf("after a restart the pane is told %+v", named)
	}

	if _, err := host.Command(f.ctx, seam.SurfaceEndpoint{PrincipalID: "p"}, seam.ReviewCommand{CommandID: "approve", ProposalID: p.ID, Revision: 1, Digest: p.Snapshot.Digest, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		state := query(t, host, seam.ReviewQuery{Action: "proposal", ProposalID: p.ID}).Proposal.State
		if state == seam.ReviewLanded {
			break
		}
		if state == seam.ReviewFailed || time.Now().After(deadline) {
			t.Fatalf("landing ended %s", state)
		}
	}
	if got := f.git(f.repo, "show", "--name-only", "--format=", "HEAD"); got != "mine.txt" {
		t.Fatalf("landed %q", got)
	}
	if data, _ := os.ReadFile(filepath.Join(f.repo, "shared.txt")); string(data) != "someone else's edit\n" {
		t.Fatalf("the other edit became %q", data)
	}
}
