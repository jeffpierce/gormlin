package tools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const secretBody = "needle HIDDEN BODY"

var walkTiers = []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject, seam.PermissionTierFull}

type walkedResult struct {
	Files []struct {
		Path string `json:"path"`
	} `json:"files"`
	Matches []struct {
		File string `json:"file"`
	} `json:"matches"`
	Complete       bool           `json:"complete"`
	Omitted        map[string]int `json:"omitted"`
	Notice         string         `json:"notice"`
	IgnoredMatches []string       `json:"ignored_matches"`
}

// walked is one list or search of the project: the names it shows, relative
// to the project with forward slashes.
type walked struct {
	walkedResult
	shown map[string]bool
	raw   string
}

func (f *decidedFixture) walk(action, directory string) walked {
	f.t.Helper()
	args := map[string]any{"action": "list", "pattern": "**/*", "directory": directory}
	if action == "search" {
		args = map[string]any{"action": "search", "pattern": "needle", "directory": directory, "limit": 0}
	}
	return f.walkArgs(args)
}

func (f *decidedFixture) walkArgs(args map[string]any) walked {
	f.t.Helper()
	result := f.call("fs", args)
	if result.IsError {
		f.t.Fatalf("%v at %s: %s", args, f.tier, result.Content)
	}
	out := walked{shown: map[string]bool{}, raw: result.Content}
	if err := json.Unmarshal([]byte(result.Content), &out.walkedResult); err != nil {
		f.t.Fatal(err)
	}
	add := func(path string) {
		rel, err := filepath.Rel(f.project, path)
		if err != nil {
			f.t.Fatal(err)
		}
		out.shown[filepath.ToSlash(rel)] = true
	}
	for _, file := range out.Files {
		add(file.Path)
	}
	for _, match := range out.Matches {
		add(match.File)
	}
	return out
}

func (f *decidedFixture) requireWalk(action string, got walked, left int, shown, hidden []string) {
	f.t.Helper()
	for _, path := range shown {
		if !got.shown[path] {
			f.t.Errorf("%s %s: %s is left out: %s", f.tier, action, path, got.raw)
		}
	}
	for _, path := range hidden {
		if got.shown[path] || strings.Contains(got.raw, filepath.Base(path)) {
			f.t.Errorf("%s %s: %s is shown: %s", f.tier, action, path, got.raw)
		}
	}
	if got.Omitted["denied"] != left || got.Omitted["unreadable"] == 0 && got.Complete != (left == 0) {
		f.t.Errorf("%s %s: denied=%d complete=%t, want %d left out: %s", f.tier, action, got.Omitted["denied"], got.Complete, left, got.raw)
	}
	if says := strings.Contains(got.Notice, "the operator's permission rules"); says != (left > 0) {
		f.t.Errorf("%s %s: notice %q with %d left out", f.tier, action, got.Notice, left)
	}
}

// eachWalk runs check for list and search at every access level, in a new
// project with work/ (open.txt, one.txt, secret/hidden.txt, secret/pub/ok.txt).
func eachWalk(t *testing.T, check func(f *decidedFixture, action string)) {
	t.Helper()
	for _, tier := range walkTiers {
		for _, action := range []string{"list", "search"} {
			t.Run(string(tier)+"/"+action, func(t *testing.T) {
				f := newDecidedFixture(t)
				f.tier, f.agent = tier, "sandy"
				writeFixtureFile(t, f.at("work/open.txt"), "needle open")
				writeFixtureFile(t, f.at("work/one.txt"), "needle one")
				writeFixtureFile(t, f.at("work/secret/hidden.txt"), secretBody)
				writeFixtureFile(t, f.at("work/secret/pub/ok.txt"), "needle ok")
				check(f, action)
			})
		}
	}
}

func TestWalkLeavesOutADeniedFolder(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rule("fs", f.at("work/secret"), seam.PermissionDeny)
		for _, directory := range []string{"work", ""} {
			f.requireWalk(action, f.walk(action, directory), 1, []string{"work/open.txt", "work/one.txt"}, []string{"work/secret/hidden.txt", "work/secret/pub/ok.txt"})
		}
	})
}

func TestWalkLeavesOutADeniedFile(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rule("fs."+action, f.at("work/one.txt"), seam.PermissionDeny)
		if err := os.Link(f.at("work/one.txt"), f.at("work/second-name.txt")); err != nil {
			f.t.Fatal(err)
		}
		// A direct call judges a file by which file it is, whatever its name.
		f.requireWalk(action, f.walk(action, "work"), 2, []string{"work/open.txt", "work/secret/hidden.txt"}, []string{"work/one.txt", "work/second-name.txt"})
	})
}

func TestWalkNeverAsks(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rule("fs", f.at("work/secret"), seam.PermissionAsk)
		f.rule("fs", f.at("work/one.txt"), seam.PermissionAsk)
		f.requireWalk(action, f.walk(action, "work"), 2, []string{"work/open.txt"}, []string{"work/secret/hidden.txt", "work/one.txt"})
		if f.asked != 0 {
			f.t.Errorf("%s asked %d times", action, f.asked)
		}
	})
}

// An Ask answered for this call covers what the same rule covers below it, and
// nothing another rule asks about or denies.
func TestWalkShowsWhatTheAnsweredRuleCovers(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rule("fs", f.at("work"), seam.PermissionAsk)
		writeFixtureFile(f.t, f.at("other/deep/n.txt"), "needle")
		linkDir(f.t, f.at("work/secret/pub"), f.at("work/again"))
		f.requireWalk(action, f.walk(action, "work"), 0, []string{"work/open.txt", "work/secret/hidden.txt"}, nil)
		f.rule("fs."+action, f.at("work/secret"), seam.PermissionAsk)
		f.asked = 0
		f.requireWalk(action, f.walk(action, "work"), 2, []string{"work/open.txt", "work/one.txt"}, []string{"work/secret/hidden.txt"})
		if f.asked != 1 {
			f.t.Errorf("asked %d times", f.asked)
		}
	})
}

func TestWalkJudgesALinkByWhereItLeads(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rule("fs", f.at("work/secret"), seam.PermissionDeny)
		linkDir(f.t, f.at("work/secret"), f.at("a/to-secret"))
		left := 1
		if err := os.Symlink(f.at("work/secret/hidden.txt"), f.at("a/alias.txt")); err == nil {
			left++
		} else {
			f.t.Logf("no file symlinks here: %v", err)
		}
		if err := os.Symlink(f.at("work/open.txt"), f.at("a/fine.txt")); err == nil {
			f.requireWalk(action, f.walk(action, "a"), left, []string{"a/fine.txt"}, []string{"a/alias.txt", "a/to-secret"})
		}
		f.requireWalk(action, f.walk(action, "a"), left, nil, []string{"a/alias.txt", "a/to-secret"})
	})
}

// The more exact subject wins over the Deny for a direct call, so the walk
// shows that folder and nothing else of the denied one.
func TestWalkShowsAnAllowBelowADeny(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rule("fs", f.at("work/secret"), seam.PermissionDeny)
		// Same subject: the Deny wins for a direct call too.
		f.rule("fs", f.at("work/secret/pub"), seam.PermissionAlwaysAllow)
		f.requireWalk(action, f.walk(action, "work"), 1, []string{"work/open.txt"}, []string{"work/secret/hidden.txt", "work/secret/pub/ok.txt"})
		writeFixtureFile(f.t, f.at("work/secret/pub/in/shut.txt"), secretBody)
		writeFixtureFile(f.t, f.at("work/secret/x/y/z.txt"), "needle z")
		writeFixtureFile(f.t, f.at("work/secret/x/beside.txt"), secretBody)
		f.rule("fs."+action, f.at("work/secret/pub"), seam.PermissionAlwaysAllow)
		f.rule("fs."+action, f.at("work/secret/x/y/z.txt"), seam.PermissionAlwaysAllow)
		f.rule("fs."+action, f.at("work/secret/pub/in"), seam.PermissionDeny)
		f.requireWalk(action, f.walk(action, "work"), 2, []string{"work/open.txt", "work/secret/pub/ok.txt", "work/secret/x/y/z.txt"},
			[]string{"work/secret/hidden.txt", "work/secret/pub/in/shut.txt", "work/secret/x/beside.txt"})
		if direct := f.walk(action, "work/secret/pub"); !direct.shown["work/secret/pub/ok.txt"] {
			f.t.Errorf("a direct %s does not honor the Allow: %s", action, direct.raw)
		}
	})
}

func TestWalkIgnoresARuleForAnotherAgentOrAction(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		f.rules = append(f.rules, seam.PermissionRule{Subject: "fs", Agent: "astra", Scope: "path:" + f.at("work/secret"), Level: seam.PermissionDeny})
		f.rule("fs.delete", f.at("work"), seam.PermissionDeny)
		f.requireWalk(action, f.walk(action, "work"), 0, []string{"work/open.txt", "work/one.txt", "work/secret/hidden.txt"}, nil)
	})
}

// A list says which gitignored files match its pattern; a denied one is not
// named there, and a denied .gitignore is not read.
func TestWalkNoticeDoesNotNameADeniedFile(t *testing.T) {
	eachWalk(t, func(f *decidedFixture, action string) {
		writeFixtureFile(f.t, f.at("work/.gitignore"), "one.txt\nopen.txt\nhidden.txt\n")
		f.rule("fs", f.at("work/one.txt"), seam.PermissionDeny)
		f.rule("fs", f.at("work/secret"), seam.PermissionDeny)
		got := f.walk(action, "work")
		f.requireWalk(action, got, 2, nil, []string{"work/one.txt", "work/secret/hidden.txt"})
		if action == "list" && strings.Join(got.IgnoredMatches, ",") != "open.txt" {
			f.t.Errorf("ignored matches %v", got.IgnoredMatches)
		}
		f.rule("fs", f.at("work/.gitignore"), seam.PermissionDeny)
		f.requireWalk(action, f.walk(action, "work"), 3, []string{"work/open.txt"}, []string{"work/one.txt"})
	})
}

// A pattern that names a denied folder is a direct call on it.
func TestListPatternInADeniedFolderIsRefusedAtEveryLevel(t *testing.T) {
	for _, tier := range walkTiers {
		f := newDecidedFixture(t)
		f.tier = tier
		writeFixtureFile(t, f.at("work/secret/hidden.txt"), secretBody)
		f.rule("fs", f.at("work/secret"), seam.PermissionDeny)
		for _, pattern := range []string{"secret/*.txt", filepath.ToSlash(f.at("work/secret/*.txt"))} {
			result := f.call("fs", map[string]any{"action": "list", "directory": "work", "pattern": pattern})
			if !result.IsError || strings.Contains(result.Content, "hidden.txt") {
				t.Errorf("%s %s: %s", tier, pattern, result.Content)
			}
		}
	}
}
