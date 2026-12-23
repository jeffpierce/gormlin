package tools_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// parityTree is top/in/wt, a checkout in a folder in a folder, each with files,
// and own/operator, the project it stands for when a worker makes the calls.
// No two entries of top have the same name.
type parityTree struct {
	*decidedFixture
	top, checkout, operator string
	entries                 []string // of top
	rulePaths               []string
	folder, alias           map[string]bool
	allowed                 map[string]bool // direct calls under the rules of this round
}

func newParityTree(t *testing.T) *parityTree {
	f := newDecidedFixture(t)
	p := &parityTree{decidedFixture: f, top: f.at("top"), checkout: f.at("top/in/wt"), folder: map[string]bool{}, alias: map[string]bool{},
		operator: filepath.Join(filepath.Dir(f.project), "own", "operator")}
	for range 3 { // a rule above a whole tree is where the trees differ
		p.rulePaths = append(p.rulePaths, p.top, f.at("top/in"), p.checkout, filepath.Dir(p.operator), p.operator)
	}
	for _, root := range []string{p.checkout, p.operator} {
		for _, name := range []string{"a/ca/f1.txt", "a/ca/f2.txt", "a/da/f3.txt", "a/ign1.txt", "b/cb/f4.txt", "b/f5.txt", "b/only.txt", "f6.txt", "ign2.txt", ".gitignore"} {
			path := filepath.Join(root, filepath.FromSlash(name))
			if name != "b/only.txt" || root == p.checkout { // the worker made this one
				writeFixtureFile(t, path, map[bool]string{true: "ign*.txt\n# needle", false: "first\nneedle in " + strings.ReplaceAll(path, ".", " ")}[name == ".gitignore"])
			}
			p.rulePaths = append(p.rulePaths, path, filepath.Dir(path))
		}
	}
	for _, name := range []string{"top/f7.txt", "top/in/f8.txt", "top/side/f9.txt"} {
		writeFixtureFile(t, f.at(name), "needle in "+strings.TrimSuffix(name, ".txt"))
		p.rulePaths = append(p.rulePaths, f.at(name))
	}
	if err := os.Link(filepath.Join(p.checkout, "b", "cb", "f4.txt"), filepath.Join(p.checkout, "hard.txt")); err != nil {
		t.Fatal(err)
	}
	p.alias[filepath.Join(p.checkout, "hard.txt")] = true
	soft := filepath.Join(p.checkout, "b", "soft.txt")
	if err := os.Symlink(filepath.Join(p.checkout, "a", "ca", "f1.txt"), soft); err != nil {
		t.Logf("no file symlinks here: %v", err)
	}
	p.alias[soft] = true
	linkDir(t, filepath.Join(p.checkout, "a", "da"), f.at("rule-link"))
	p.rulePaths = append(p.rulePaths, f.at("rule-link"), filepath.Join(p.checkout, "missing"))
	if err := filepath.WalkDir(p.top, func(path string, entry fs.DirEntry, err error) error {
		if err == nil {
			p.entries, p.folder[path] = append(p.entries, path), entry.IsDir()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return p
}

// direct reports whether a call on path itself goes through without asking.
func (p *parityTree) direct(action, path string) bool {
	if allowed, ok := p.allowed[path]; ok {
		return allowed
	}
	p.asked, p.decideOnly = 0, true
	defer func() { p.decideOnly = false }()
	p.allowed[path] = !p.call("fs", map[string]any{"action": action, "directory": path, "pattern": "needle"}).IsError && p.asked == 0
	return p.allowed[path]
}

// expected is the whole answer of a list or search of start, made of direct
// calls, and the entries it must not name. gaps counts second names in a closed
// folder, which only listing that folder could find.
func (p *parityTree) expected(action, start string) (want map[string]any, closed []string, gaps int) {
	allowed := map[string]bool{}
	for _, path := range p.entries {
		allowed[path] = p.direct(action, path)
	}
	shown, ignored, left := []string{}, []string{}, 0
	rules := filepath.Join(p.checkout, ".gitignore")
	inside := func(path string) bool { return strings.HasPrefix(path, start+string(filepath.Separator)) }
	for _, path := range p.entries {
		switch {
		case !inside(path):
		case !allowed[path]:
			if allowed[filepath.Dir(path)] {
				left++
			}
			if !p.folder[path] {
				closed = append(closed, filepath.Base(path))
			}
		case p.folder[path]:
		case p.alias[path] && !allowed[filepath.Dir(path)]:
			closed = append(closed, filepath.Base(path))
			gaps++
		case strings.HasPrefix(filepath.Base(path), "ign") && inside(rules) && allowed[rules]:
			rel, _ := filepath.Rel(start, path)
			ignored = append(ignored, filepath.ToSlash(rel))
		default:
			shown = append(shown, p.answer(action, path))
		}
	}
	omitted := map[string]any{}
	for kind, count := range map[string]int{"denied": left, "ignored": len(ignored)} {
		if count > 0 {
			omitted[kind] = float64(count)
		}
	}
	want = map[string]any{"count": float64(len(shown)), "examined": float64(len(shown)), "complete": left == 0}
	slices.Sort(shown)
	want["shown"] = fmt.Sprint(shown)
	if len(omitted) > 0 {
		want["omitted"] = omitted
	}
	if action == "list" && len(ignored) > 0 {
		want["ignored_matches"] = fmt.Sprint(ignored)
	}
	return want, closed, gaps
}

// answer is what a list or search says about a file it shows.
func (p *parityTree) answer(action, path string) string {
	p.t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		p.t.Fatal(err)
	}
	if action == "list" {
		return fmt.Sprintf("%s: %d bytes", path, len(body))
	}
	for i, line := range strings.Split(string(body), "\n") {
		if strings.Contains(line, "needle") {
			return fmt.Sprintf("%s:%d: %s", path, i+1, line) // each has one
		}
	}
	return path
}

// walked is the answer the tool gives, in the form of expected.
func (p *parityTree) walked(action, start string) (map[string]any, string) {
	p.t.Helper()
	args := map[string]any{"action": action, "directory": start, "pattern": "**/*"}
	if action == "search" {
		args["pattern"], args["limit"] = "needle", 0
	}
	result := p.call("fs", args)
	got := map[string]any{}
	if err := json.Unmarshal([]byte(result.Content), &got); err != nil || result.IsError {
		p.t.Fatalf("%s %s: %s", action, start, result.Content)
	}
	names := func(key string) string {
		list, _ := got[key].([]any)
		found := []string{}
		for _, entry := range list {
			if file, ok := entry.(map[string]any); ok {
				if entry = fmt.Sprintf("%v: %v bytes", file["path"], file["size"]); key == "matches" {
					entry = fmt.Sprintf("%v:%v: %v", file["file"], file["line"], file["text"])
				}
			}
			found = append(found, fmt.Sprint(entry))
		}
		slices.Sort(found)
		return fmt.Sprint(found)
	}
	if action == "list" {
		got["shown"] = names("files")
	} else {
		got["shown"] = names("matches")
	}
	if _, ok := got["ignored_matches"]; ok {
		got["ignored_matches"] = names("ignored_matches")
	}
	omitted, _ := got["omitted"].(map[string]any)
	notice := fmt.Sprint(got["notice"])
	if strings.Contains(notice, "the operator's permission rules") != (omitted["denied"] != nil) {
		p.t.Errorf("%s %s: the notice does not say what was left out: %s", action, start, result.Content)
	}
	for _, key := range []string{"files", "matches", "pattern", "notice"} {
		delete(got, key)
	}
	return got, result.Content
}

// A list or search answers exactly what direct calls on every entry add up to,
// in everything it returns. Random rules on folders, files, links and missing
// paths and on the folders above both projects, also for a worker whose checkout
// stands for the operator's project folder, from above, at and in the checkout.
func TestWalkShowsExactlyWhatADirectCallAllows(t *testing.T) {
	for _, mode := range []struct {
		tier   seam.PermissionTier
		worker bool
		rounds uint64
	}{{seam.PermissionTierFull, false, 60}, {seam.PermissionTierPlan, true, 60}, {seam.PermissionTierProject, false, 4}, {seam.PermissionTierProject, true, 4}} {
		for _, action := range []string{"list", "search"} {
			t.Run(fmt.Sprintf("%s/worker %t/%s", mode.tier, mode.worker, action), func(t *testing.T) {
				p := newParityTree(t)
				p.tier, p.agent = mode.tier, "sandy"
				compared, left, gaps := map[string]int{}, 0, 0
				for round := range mode.rounds {
					p.randomRules(rand.New(rand.NewPCG(round, 7)), action, mode.worker)
					for _, start := range []string{p.top, p.checkout, filepath.Join(p.checkout, "b")} {
						if !p.direct(action, start) {
							continue
						}
						want, closed, missed := p.expected(action, start)
						got, raw := p.walked(action, start)
						if fmt.Sprint(got) != fmt.Sprint(want) {
							t.Errorf("round %d from %s:\n%s", round, start, strings.ReplaceAll(fmt.Sprintf(" got %v\nwant %v\nrules %v", got, want, p.rules), filepath.Dir(p.project), "."))
						}
						for _, name := range closed {
							if strings.Contains(raw, name) {
								t.Errorf("round %d from %s: the answer names %s: %s\nrules %v", round, start, name, raw, p.rules)
							}
						}
						compared[filepath.Base(start)]++
						left, gaps = left+len(closed), gaps+missed
					}
				}
				if len(compared) != 3 || left == 0 {
					t.Fatalf("compared %v, %d left out: the rules decided too little", compared, left)
				}
				t.Logf("compared %v, %d files left out, %d second names in a closed folder", slices.Sorted(maps.Keys(compared)), left, gaps)
			})
		}
	}
}

// randomRules sets up to five rules, and the grant a worker's calls run on.
func (p *parityTree) randomRules(random *rand.Rand, action string, worker bool) {
	pick := func(from ...string) string { return from[random.IntN(len(from))] }
	other := map[string]string{"list": "search", "search": "list"}[action]
	p.rules, p.allowed = nil, map[string]bool{}
	for range 1 + random.IntN(5) {
		p.rules = append(p.rules, seam.PermissionRule{Subject: pick("*", "fs", "fs."+action, "fs."+action, "fs."+other), Agent: pick("*", "sandy", "astra"),
			Scope: "path:" + pick(p.rulePaths...), Level: seam.PermissionLevel(pick(string(seam.PermissionDeny), string(seam.PermissionDeny), string(seam.PermissionAsk), string(seam.PermissionAlwaysAllow)))})
	}
	if worker {
		p.asWorker(p.operator, p.checkout)
	}
}
