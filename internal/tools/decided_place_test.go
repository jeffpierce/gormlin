package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// What an fs action opens is what the permission decision was made about. The
// folder it was about is swapped for a link once the call is decided, or while
// the operator is asked: another folder, also one the agent may read, is
// neither read nor changed.
func TestFSOpensOnlyWhatWasDecidedAbout(t *testing.T) {
	swaps := []struct {
		name   string
		target func(*decidedFixture) string
		ask    bool
	}{
		{"to a denied project folder", func(f *decidedFixture) string { return f.at("other") }, false},
		{"to a project folder while asked", func(f *decidedFixture) string { return f.at("other") }, true},
		{"to an added folder", func(f *decidedFixture) string { return f.added }, false},
		{"to outside", func(f *decidedFixture) string { return f.outside }, false},
		{"to outside while asked", func(f *decidedFixture) string { return f.outside }, true},
	}
	for _, action := range decidedActions() {
		for _, swap := range swaps {
			t.Run(action.name+"/"+swap.name, func(t *testing.T) {
				f := newDecidedFixture(t)
				if swap.ask {
					f.rule("fs", f.at("a"), seam.PermissionAsk)
					f.duringAsk = f.swap(swap.target(f))
				} else {
					f.rule("fs", f.at("other"), seam.PermissionDeny)
					f.afterDecision = f.swap(swap.target(f))
				}
				others := []string{f.at("other"), f.added, f.outside}
				before := contentsOf(t, others...)
				result := f.call("fs", action.args)
				if !result.IsError || !strings.Contains(result.Content, "replaced") && !strings.Contains(result.Content, "outside") {
					t.Errorf("not refused: %s", result.Content)
				}
				if strings.Contains(result.Content, "replaced") && !strings.Contains(result.Content, "Try again") {
					t.Errorf("the refusal does not say to try again: %s", result.Content)
				}
				if strings.Contains(result.Content, otherBody) || contentsOf(t, others...) != before {
					t.Errorf("another folder was read or changed: %s", result.Content)
				}
				if copied, err := os.ReadFile(f.at("from/n.txt")); err == nil {
					t.Errorf("a file was taken from the other folder: %q", copied)
				}
				if body, err := os.ReadFile(f.at("from/s.txt")); err != nil || string(body) != "source inside" {
					t.Errorf("the source is gone: %q %v", body, err)
				}
				if swap.ask != (f.asked == 1) {
					t.Errorf("asked %d times", f.asked)
				}
			})
		}
	}
}

// Many editors save by putting a new file in the place of the old one. The
// call was decided about that name in that folder, so it goes on, once.
func TestFSWorksOnAFileSavedSinceTheDecision(t *testing.T) {
	for _, action := range decidedActions() {
		for _, ask := range []bool{false, true} {
			f := newDecidedFixture(t)
			save := f.saveOver("a/x.txt", "saved inside")
			if ask {
				f.rule("fs", f.at("a"), seam.PermissionAsk)
				f.duringAsk = save
			} else {
				f.afterDecision = save
			}
			result := f.call("fs", action.args)
			if result.IsError {
				t.Errorf("%s ask=%t: %s", action.name, ask, result.Content)
				continue
			}
			if action.after == "" {
				continue
			}
			body, err := os.ReadFile(f.at(action.after))
			if action.body == "" && !os.IsNotExist(err) || action.body != "" && string(body) != action.body {
				t.Errorf("%s ask=%t: %s holds %q, %v", action.name, ask, action.after, body, err)
			}
		}
	}
}

// Decided again is not allowed again: the new file can be one that a rule
// denies by another name, or that a rule asks about.
func TestFSDecidesAgainByTheSameRules(t *testing.T) {
	for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
		f := newDecidedFixture(t)
		f.rule("fs", f.at("other/x.txt"), level)
		f.afterDecision = func() {
			if err := os.Link(f.at("other/x.txt"), f.at("a/link.tmp")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(f.at("a/link.tmp"), f.at("a/x.txt")); err != nil {
				t.Fatal(err)
			}
		}
		result := f.call("fs", map[string]any{"action": "read", "path": "a/x.txt"})
		if !result.IsError || !strings.Contains(result.Content, "Try again") || strings.Contains(result.Content, otherBody) {
			t.Errorf("%s: %s", level, result.Content)
		}
	}
}

// The folders a new file needs can be made by another call meanwhile; a link
// under such a name is not one of them.
func TestFSNewFileInAFolderMadeSinceTheDecision(t *testing.T) {
	write := map[string]any{"action": "write", "path": "a/p/q/new.txt", "content": "new"}
	f := newDecidedFixture(t)
	f.afterDecision = func() { writeFixtureFile(t, f.at("a/p/q/beside.txt"), "beside") }
	if result := f.call("fs", write); result.IsError {
		t.Errorf("a folder made meanwhile: %s", result.Content)
	}
	f = newDecidedFixture(t)
	f.rule("fs", f.at("other"), seam.PermissionDeny)
	f.afterDecision = func() { linkDir(t, f.at("other"), f.at("a/p")) }
	before := contentsOf(t, f.at("other"))
	if result := f.call("fs", write); !result.IsError || !strings.Contains(result.Content, "Try again") || contentsOf(t, f.at("other")) != before {
		t.Errorf("a link made meanwhile: %s", result.Content)
	}
}

// The folder decided about is moved to where a rule denies it, and its old
// name leads there: the folder is the same one, and it is not where it was.
func TestFSRefusesTheDecidedFolderAtAnotherPlace(t *testing.T) {
	for _, args := range []map[string]any{{"action": "read", "path": "a/x.txt"}, {"action": "write", "path": "a/x.txt", "content": "new"},
		{"action": "list", "directory": "a", "pattern": "*"}, {"action": "delete", "path": "a/x.txt"}} {
		f := newDecidedFixture(t)
		f.rule("fs", f.at("denied"), seam.PermissionDeny)
		f.afterDecision = func() {
			if err := os.MkdirAll(f.at("denied"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(f.at("a"), f.at("denied/a")); err != nil {
				t.Fatal(err)
			}
			linkDir(t, f.at("denied/a"), f.at("a"))
		}
		if result := f.call("fs", args); !result.IsError || !strings.Contains(result.Content, "Try again") {
			t.Errorf("%v: %s", args["action"], result.Content)
		}
	}
}

// A pattern can name a folder the directory does not hold: the rules are asked
// about that folder too.
func TestFSListPatternFolderIsDecidedAbout(t *testing.T) {
	f := newDecidedFixture(t)
	pattern := map[string]any{"action": "list", "pattern": filepath.ToSlash(filepath.Join(f.added, "*.txt"))}
	if result := f.call("fs", pattern); result.IsError || !strings.Contains(result.Content, "x.txt") {
		t.Fatalf("an added folder: %s", result.Content)
	}
	f.rule("fs.list", f.added, seam.PermissionDeny)
	if result := f.call("fs", pattern); !result.IsError || strings.Contains(result.Content, "x.txt\"") {
		t.Errorf("a denied folder was listed: %s", result.Content)
	}
}

// A folder the pattern names below the directory has its own decision: it can
// be a link to a folder with rules of its own, also one put there since.
func TestFSListPatternBelowTheDirectoryIsDecidedAbout(t *testing.T) {
	below := map[string]any{"action": "list", "directory": "a", "pattern": "to/d/*.txt"}
	for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
		f := newDecidedFixture(t)
		linkDir(t, f.at("other"), f.at("a/to"))
		if result := f.call("fs", below); result.IsError || !strings.Contains(result.Content, "y.txt") {
			t.Fatalf("without a rule: %s", result.Content)
		}
		f.rule("fs", f.at("other"), level)
		result := f.call("fs", below)
		if level == seam.PermissionDeny && (!result.IsError || strings.Contains(result.Content, "y.txt\"")) {
			t.Errorf("a denied folder was listed: %s", result.Content)
		}
		if level == seam.PermissionAsk && (result.IsError || f.asked != 1) {
			t.Errorf("asked %d times: %s", f.asked, result.Content)
		}
	}
	f := newDecidedFixture(t)
	f.rule("fs", f.at("other"), seam.PermissionDeny)
	f.afterDecision = func() { linkDir(t, f.at("other"), f.at("a/to")) }
	if result := f.call("fs", below); !result.IsError || strings.Contains(result.Content, "y.txt\"") {
		t.Errorf("a denied folder linked since the decision was listed: %s", result.Content)
	}
	// One Ask rule for both folders is one question.
	f = newDecidedFixture(t)
	f.rule("fs", f.at("a"), seam.PermissionAsk)
	if result := f.call("fs", map[string]any{"action": "list", "directory": "a", "pattern": "d/*.txt"}); result.IsError || f.asked != 1 {
		t.Errorf("asked %d times: %s", f.asked, result.Content)
	}
}

// A delete and a move act on a link itself, so a rule on the folder that holds
// the link decides them, not only one on where the link leads.
func TestFSRulesCoverTheLinkThatIsRemoved(t *testing.T) {
	for _, args := range []map[string]any{{"action": "delete", "path": "other/link"}, {"action": "move", "source": "other/link", "destination": "from/link"}} {
		f := newDecidedFixture(t)
		linkDir(t, f.at("a"), f.at("other/link"))
		f.rule("fs", f.at("other"), seam.PermissionDeny)
		if result := f.call("fs", args); !result.IsError {
			t.Errorf("%v: %s", args["action"], result.Content)
		}
		if _, err := os.Lstat(f.at("other/link")); err != nil {
			t.Errorf("%v: %v", args["action"], err)
		}
	}
}

// Ordinary links in the project keep working for every action.
func TestFSWorksThroughAProjectLink(t *testing.T) {
	for _, action := range decidedActions() {
		f := newDecidedFixture(t)
		writeFixtureFile(t, f.at("a/x.txt"), "saved inside")
		if err := os.Rename(f.at("a"), f.at("real")); err != nil {
			t.Fatal(err)
		}
		linkDir(t, f.at("real"), f.at("a"))
		if result := f.call("fs", action.args); result.IsError {
			t.Errorf("%s: %s", action.name, result.Content)
		}
	}
}

// The folder a command starts in is the one it was decided to start in.
func TestExecStartsOnlyInTheDecidedFolder(t *testing.T) {
	for _, ask := range []bool{false, true} {
		for _, swapped := range []bool{false, true} {
			f := newDecidedFixture(t)
			var refused error
			f.registry.RegisterRich(tools.ToolDefinition{Name: "exec", InputSchema: []byte(`{"type":"object"}`)}, execProbe(f, &refused))
			f.rule("exec", f.at("other"), seam.PermissionDeny)
			if swapped && !ask {
				f.afterDecision = f.swap(f.at("other"))
			}
			if ask {
				f.rule("exec", f.at("a"), seam.PermissionAsk)
				if swapped {
					f.duringAsk = f.swap(f.at("other"))
				}
			}
			if result := f.call("exec", map[string]any{"command": "x", "workdir": "a"}); result.IsError {
				t.Fatal(result.Content)
			}
			if swapped != (refused != nil) || swapped && !strings.Contains(refused.Error(), "Try again") {
				t.Errorf("ask=%t swapped=%t: %v", ask, swapped, refused)
			}
		}
	}
	// The tool trims its working folder, so the rules are matched trimmed.
	f := newDecidedFixture(t)
	var refused error
	f.registry.RegisterRich(tools.ToolDefinition{Name: "exec", InputSchema: []byte(`{"type":"object"}`)}, execProbe(f, &refused))
	f.rule("exec", f.at("other"), seam.PermissionDeny)
	if result := f.call("exec", map[string]any{"command": "x", "workdir": " " + f.at("other")}); !result.IsError {
		t.Error("a space before the denied working folder let it through")
	}
}
