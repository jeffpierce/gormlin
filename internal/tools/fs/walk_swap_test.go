package fs

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type swapCase struct {
	name, directory string
	prepare         func(*swapFixture)
	judged          string // the moment of the swap; empty: when the call is decided
	swap            func(*swapFixture)
	shown, hidden   []string
	denied          int  // the closed folder counts as one where the walk meets it
	still           bool // the walk still reaches the judged entry, so nothing was replaced
}

func swapCases() []swapCase {
	allowBelow := func(s *swapFixture) {
		s.rule("fs.list", "shut/way/pub", seam.PermissionAlwaysAllow)
		s.rule("fs.search", "shut/way/pub", seam.PermissionAlwaysAllow)
	}
	return []swapCase{
		{name: "a folder", judged: "x/d",
			swap:  func(s *swapFixture) { s.rename("x/d", "d-aside"); s.link("shut", "x/d") },
			shown: []string{"keep.txt"}, hidden: []string{"open.txt"}, denied: 2},
		{name: "a folder above by fs.move", judged: "x/d",
			prepare: func(s *swapFixture) { s.write("f/f.txt", ""); s.link("shut", "f/d") },
			swap:    func(s *swapFixture) { s.move("x", "x-aside"); s.move("f", "x") },
			shown:   []string{"keep.txt", "open.txt"}, hidden: []string{"hidden.txt"}, denied: 2, still: true},
		{name: "a file for a file", directory: "x", judged: "x/d/open.txt",
			swap:  func(s *swapFixture) { s.rename("shut/hidden.txt", "x/d/open.txt") },
			shown: []string{"keep.txt", "seen.txt"}, hidden: []string{"open.txt"}, denied: 1},
		{name: "a file for a link", directory: "x", judged: "x/d/open.txt", prepare: (*swapFixture).needFileLinks,
			swap: func(s *swapFixture) {
				s.rename("x/d/open.txt", "aside.txt")
				s.linkFile("shut/hidden.txt", "x/d/open.txt")
			},
			shown: []string{"keep.txt", "seen.txt"}, hidden: []string{"open.txt"}, denied: 1},
		{name: "a file for a link in its folder", judged: "x/d/open.txt", // an os.Root follows this one
			prepare: func(s *swapFixture) {
				s.needFileLinks()
				s.write("x/d/in/closed.txt", hiddenBody)
				s.rule("fs", "x/d/in", seam.PermissionDeny)
			},
			swap: func(s *swapFixture) {
				s.rename("x/d/open.txt", "aside.txt")
				s.linkRelative("in/closed.txt", "x/d/open.txt")
			},
			shown: []string{"keep.txt", "seen.txt"}, hidden: []string{"open.txt"}, denied: 3},
		{name: "the root", directory: "x/d",
			swap:   func(s *swapFixture) { s.rename("x/d", "d-aside"); s.rename("shut/d", "x/d") },
			hidden: []string{"open.txt", "seen.txt", "hidden.txt"}, denied: 1},
		{name: "a folder above the root by fs.move", directory: "x/w/d",
			prepare: func(s *swapFixture) { s.write("x/w/d/own.txt", ""); s.write("f/f.txt", ""); s.link("shut", "f/w") },
			swap:    func(s *swapFixture) { s.move("x", "x-aside"); s.move("f", "x") },
			hidden:  []string{"own.txt", "hidden.txt"}, denied: 1},
		{name: "a gitignore", directory: "x", judged: "x/d/.gitignore",
			swap:  func(s *swapFixture) { s.rename("shut/.gitignore", "x/d/.gitignore") },
			shown: []string{"keep.txt", "open.txt", "seen.txt"}, denied: 1},
		{name: "the way to an allowed folder", judged: "shut/way", prepare: allowBelow,
			swap:  func(s *swapFixture) { s.rename("shut/way", "way-aside"); s.link("shut/other", "shut/way") },
			shown: []string{"keep.txt", "open.txt"}, hidden: []string{"ok.txt"}, denied: 2},
		{name: "an allowed folder", judged: "shut/way/pub", prepare: allowBelow,
			swap: func(s *swapFixture) {
				s.rename("shut/way/pub", "pub-aside")
				s.link("shut/other/pub", "shut/way/pub")
			},
			shown: []string{"keep.txt", "open.txt"}, hidden: []string{"ok.txt"}, denied: 2},
		{name: "below an allowed folder", judged: "shut/way/pub/more", prepare: allowBelow,
			swap: func(s *swapFixture) {
				s.rename("shut/way/pub/more", "more-aside")
				s.link("shut/other/pub", "shut/way/pub/more")
			},
			shown: []string{"keep.txt", "ok.txt"}, hidden: []string{"ok2.txt"}, denied: 2},
	}
}

// What a ruled walk lists, looks at and reads is what the rules decided about.
// Each case puts something else in the place of an entry at the moment between
// the two; the walk leaves it out, counts it and answers the rest.
func TestRuledWalkReadsOnlyWhatItJudged(t *testing.T) {
	for _, test := range swapCases() {
		for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierFull} {
			for _, action := range []string{"list", "search"} {
				for _, fileRule := range []bool{false, true} {
					rules := map[bool]string{false: "folder rules", true: "a file rule"}[fileRule]
					t.Run(strings.Join([]string{test.name, string(tier), action, rules}, "/"), func(t *testing.T) {
						s := newSwapFixture(t)
						if fileRule {
							s.rule("fs", "nowhere.txt", seam.PermissionDeny)
						}
						if test.prepare != nil {
							test.prepare(s)
						}
						swapped := false
						swap := func() { swapped = true; test.swap(s) }
						if test.judged == "" {
							s.decided = swap
						} else {
							s.onJudged(test.judged, swap)
						}
						args := map[string]any{"action": action, "directory": test.directory, "pattern": "**/*"}
						if action == "search" {
							args["pattern"] = "."
						}
						result := s.call(tier, args)
						if !swapped {
							t.Fatalf("nothing was swapped: %s", result.Content)
						}
						want := test
						if action == "list" && runtime.GOOS != "windows" && test.judged == "x/d/open.txt" {
							// The judgement itself read the size and time, so the list has those
							// of the judged file and looks at nothing again.
							want.shown, want.hidden = append([]string{"open.txt"}, test.shown...), nil
							want.denied, want.still = test.denied-1, true
						}
						checkSwapped(t, result.Content, want)
					})
				}
			}
		}
	}
}

func checkSwapped(t *testing.T, content string, want swapCase) {
	t.Helper()
	var got struct {
		Files []struct {
			Path string
			Size int
		}
		Omitted  map[string]int
		Complete bool
		Notice   string
	}
	if err := json.Unmarshal([]byte(content), &got); err != nil {
		t.Fatalf("no answer: %s", content)
	}
	if strings.Contains(content, "HIDDEN") {
		t.Errorf("hidden text was returned: %s", content)
	}
	for _, file := range got.Files {
		if file.Size == len(hiddenBody) {
			t.Errorf("the list tells the size of a hidden file as that of %s", file.Path)
		}
	}
	for _, name := range want.shown {
		if !strings.Contains(content, name) {
			t.Errorf("%s is left out: %s", name, content)
		}
	}
	for _, name := range want.hidden {
		if strings.Contains(content, name) {
			t.Errorf("%s is shown: %s", name, content)
		}
	}
	denied := got.Omitted["denied"]
	if want.name == "a gitignore" && denied == 2 {
		denied = 1 // left out as rules, and again as a file the folder's listing named
	}
	if denied != want.denied || got.Complete != (denied == 0) || strings.Contains(got.Notice, "in the place of") == want.still {
		t.Errorf("%d counted as denied, want %d; notice %q: %s", denied, want.denied, got.Notice, content)
	}
}

// A link is judged by where it leads; one put in its place leads elsewhere.
func TestRuledWalkReadsTheFileTheJudgedLinkLedTo(t *testing.T) {
	for _, swapped := range []bool{false, true} {
		s := newSwapFixture(t)
		s.needFileLinks()
		s.write("fine.txt", "needle fine")
		s.linkFile("fine.txt", "x/d/l.txt")
		if swapped {
			s.onJudged("x/d/l.txt", func() { s.rename("x/d/l.txt", "aside.txt"); s.linkFile("shut/hidden.txt", "x/d/l.txt") })
		}
		result := s.call(seam.PermissionTierFull, map[string]any{"action": "search", "directory": "x", "pattern": "."})
		if swapped {
			checkSwapped(t, result.Content, swapCase{shown: []string{"keep.txt", "open.txt"}, hidden: []string{"l.txt"}, denied: 1})
		} else if !strings.Contains(result.Content, "needle fine") {
			t.Errorf("the link was not followed: %s", result.Content)
		}
	}
}

// Two links lead to one path. The file there is another one when the second is
// judged: another name of a denied file.
func TestRuledWalkJudgesWhatEachLinkLedTo(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierFull} {
		s := newSwapFixture(t)
		s.needFileLinks()
		s.rule("fs.search", "shut/hidden.txt", seam.PermissionDeny)
		s.rule("fs", "fine.txt", seam.PermissionAlwaysAllow)
		s.write("fine.txt", "needle fine")
		s.linkFile("fine.txt", "x/d/l1.txt")
		s.linkFile("fine.txt", "x/d/l2.txt")
		swap := func() {
			s.rename("fine.txt", "aside.txt")
			s.check(os.Link(s.at("shut/hidden.txt"), s.at("fine.txt")))
		}
		s.onJudged("x/d/l1.txt", swap)
		result := s.call(tier, map[string]any{"action": "search", "directory": "x", "pattern": "needle"})
		if _, err := os.Stat(s.at("aside.txt")); err != nil {
			t.Fatalf("%s: nothing was swapped: %s", tier, result.Content)
		}
		if strings.Contains(result.Content, "HIDDEN") || !strings.Contains(result.Content, "needle keep") {
			t.Errorf("%s: %s", tier, result.Content)
		}
	}
}

// The same for the ignore files two folders link to: the second folder's leads
// to another name of a denied one by then, whose patterns must not count.
func TestWalkJudgesTheIgnoreFileEachLinkLedTo(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject, seam.PermissionTierFull} {
		s := newSwapFixture(t)
		s.needFileLinks()
		s.rule("fs.search", "shut/ig.txt", seam.PermissionDeny)
		s.rule("fs", "ig.txt", seam.PermissionAlwaysAllow)
		s.write("shut/ig.txt", "late.txt")
		s.write("ig.txt", "none")
		s.write("x/i/a/z/early.txt", "needle early")
		s.write("x/i/b/late.txt", "needle late")
		s.linkFile("ig.txt", "x/i/a/.gitignore")
		s.linkFile("ig.txt", "x/i/b/.gitignore")
		swapped := false
		testHookBeforeEnumerate = func(path string) { // a's ignore file was read by now
			if path == s.at("x/i/a/z") {
				swapped = true
				s.rename("ig.txt", "aside.txt")
				s.check(os.Link(s.at("shut/ig.txt"), s.at("ig.txt")))
			}
		}
		result := s.call(tier, map[string]any{"action": "search", "directory": "x/i", "pattern": "needle"})
		testHookBeforeEnumerate = nil
		if !swapped || !strings.Contains(result.Content, "needle early") || !strings.Contains(result.Content, "needle late") {
			t.Errorf("%s, swapped %v: %s", tier, swapped, result.Content)
		}
	}
}

// The same for a root that is a file: a search of one named file.
func TestRuledSearchOfOneFileReadsOnlyWhatWasDecided(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierFull} {
		args := map[string]any{"action": "search", "directory": "x/d/open.txt", "pattern": "needle"}
		s := newSwapFixture(t)
		s.decided = func() { s.rename("x/d", "d-aside"); s.link("shut", "x/d") }
		checkSwapped(t, s.call(tier, args).Content, swapCase{hidden: []string{"open.txt"}, denied: 1})
		s = newSwapFixture(t)
		if result := s.call(tier, args); !strings.Contains(result.Content, "needle open") {
			t.Errorf("%s: %s", tier, result.Content)
		}
		// An editor saved the file anew: it is decided again, and read.
		s = newSwapFixture(t)
		s.write("x/new", "needle saved")
		s.decided = func() { s.rename("x/new", "x/d/open.txt") }
		if result := s.call(tier, args); !strings.Contains(result.Content, "needle saved") {
			t.Errorf("%s: a saved file: %s", tier, result.Content)
		}
		// The ignore rules beside it count, unless they are closed.
		s = newSwapFixture(t)
		s.write("x/d/.gitignore", "open.txt")
		if result := s.call(tier, args); !strings.Contains(result.Content, `"ignored":1`) {
			t.Errorf("%s: an ignored file: %s", tier, result.Content)
		}
		s.rule("fs", "x/d/.gitignore", seam.PermissionDeny)
		if result := s.call(tier, args); !strings.Contains(result.Content, "needle open") {
			t.Errorf("%s: a closed .gitignore was read: %s", tier, result.Content)
		}
	}
}

// Another program can rename the folder a walk is in, also the one it started in.
func TestRuledWalkDoesNotHoldItsFoldersInPlace(t *testing.T) {
	for _, directory := range []string{"x", "x/d"} {
		s := newSwapFixture(t)
		s.onJudged("x/d/open.txt", func() { s.rename("x/d", "x/d2") })
		result := s.call(seam.PermissionTierFull, map[string]any{"action": "search", "directory": directory, "pattern": "needle"})
		if !strings.Contains(result.Content, "needle open") || !strings.Contains(result.Content, "needle seen") {
			t.Errorf("from %s the walk lost its folder: %s", directory, result.Content)
		}
	}
}
