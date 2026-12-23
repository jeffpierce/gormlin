package tools_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An editor saves while the operator is asked; new files and folders are made.
func TestChangesInFullWithARuleDoTheirWork(t *testing.T) {
	for _, action := range changes() {
		for _, moment := range []string{"", "before the rules", "after the decision", "while asked"} {
			for _, linked := range []bool{false, true} {
				what := fmt.Sprintf("%s, saved %s, linked=%t", action.name, moment, linked)
				f := changeFixture(t)
				if linked {
					f.must(os.Rename(f.at("a"), f.at("real")))
					linkDir(t, f.at("real"), f.at("a"))
				}
				save := f.saveOver("a/x.txt", "saved inside")
				if moment == "" {
					save()
				} else {
					changeMoments[moment](f, save)
				}
				if result := f.call("fs", action.args); result.IsError {
					t.Errorf("%s: %s", what, result.Content)
					continue
				}
				body, err := os.ReadFile(f.at(action.after))
				if action.body == "" && !os.IsNotExist(err) || action.body != "" && string(body) != action.body {
					t.Errorf("%s: %s holds %q, %v", what, action.after, body, err)
				}
				if want := map[bool]int{true: 1}[moment == "while asked"]; f.asked != want {
					t.Errorf("%s: asked %d times", what, f.asked)
				}
			}
		}
	}
}

// Another name of a denied file, put there since, is decided again and denied.
func TestChangesInFullDecideASavedFileAgain(t *testing.T) {
	for _, action := range changes() {
		if path, _ := action.args["path"].(string); path != "a/x.txt" && action.args["source"] != "a/x.txt" && action.args["destination"] != "a/x.txt" {
			continue
		}
		f := changeFixture(t)
		f.rule("fs", f.at("other/x.txt"), seam.PermissionDeny)
		var before string
		f.afterDecision = func() {
			f.must(os.Remove(f.at("a/x.txt")))
			f.must(os.Link(f.at("other/x.txt"), f.at("a/x.txt")))
			before = contentsOf(t, f.project)
		}
		f.requireReplaced(action.name, f.call("fs", action.args))
		if now := contentsOf(t, f.project); now != before {
			t.Errorf("%s: files changed:\n%s\nwas:\n%s", action.name, now, before)
		}
	}
}

// A delete and a move take a link away from the folder that holds it, so a rule
// on that folder decides them in Full too.
func TestRulesInFullCoverTheLinkThatIsRemoved(t *testing.T) {
	for _, args := range []map[string]any{{"action": "delete", "path": "other/link"}, {"action": "move", "source": "other/link", "destination": "from/link"},
		{"action": "move", "source": "from/s.txt", "destination": "other/link", "overwrite": true}} {
		f := changeFixture(t)
		linkDir(t, f.at("a"), f.at("other/link"))
		before := contentsOf(t, f.project)
		if result := f.call("fs", args); !result.IsError || contentsOf(t, f.project) != before {
			t.Errorf("%v: %s", args, result.Content)
		}
	}
}

// A worker's checkout is judged as the operator's project.
func TestChangesInACheckoutWorkOnlyWhereTheCallWasDecided(t *testing.T) {
	for _, action := range changes() {
		for _, swapped := range []bool{false, true} {
			f := newDecidedFixture(t)
			f.tier, f.agent = seam.PermissionTierFull, "sandy"
			operator := filepath.Join(filepath.Dir(f.project), "own", "operator")
			writeFixtureFile(t, f.at("a/x.txt"), "saved inside")
			writeFixtureFile(t, f.at("from/g/z.txt"), "folder inside")
			f.astra("fs", filepath.Join(operator, "other"), seam.PermissionDeny)
			f.asWorker(operator, f.project)
			if result := f.call("fs", map[string]any{"action": "delete", "path": "other/x.txt"}); !result.IsError {
				t.Fatalf("the rule does not reach the checkout: %s", result.Content)
			}
			var before string
			if swapped {
				f.afterDecision = func() {
					f.relink("a", "other")
					before = contentsOf(t, f.project)
				}
			}
			result := f.call("fs", action.args)
			if swapped {
				f.requireReplaced(action.name, result)
				if now := contentsOf(t, f.project); now != before {
					t.Errorf("%s: files changed:\n%s\nwas:\n%s", action.name, now, before)
				}
			} else if body, _ := os.ReadFile(f.at(action.after)); result.IsError || string(body) != action.body {
				t.Errorf("%s: %q %s", action.name, body, result.Content)
			}
		}
	}
}

// A share is reached by the network, which Full does not refuse.
func TestChangesOverTheNetworkWithARule(t *testing.T) {
	probe := changeFixture(t)
	volume := filepath.VolumeName(probe.project)
	if len(volume) != 2 {
		t.Skip("no Windows drive")
	}
	if _, err := os.Stat(`\\localhost\` + volume[:1] + "$" + probe.at("a")[2:]); err != nil {
		t.Skipf("no administrative share here: %v", err)
	}
	for _, action := range changes() {
		f := changeFixture(t)
		writeFixtureFile(t, f.at("a/x.txt"), "saved inside")
		f.approve = approveAll
		args := map[string]any{}
		for key, value := range action.args {
			if path, ok := value.(string); ok && (key == "path" || key == "source" || key == "destination") {
				value = `\\localhost\` + volume[:1] + "$" + f.at(path)[2:]
			}
			args[key] = value
		}
		result := f.call("fs", args)
		body, _ := os.ReadFile(f.at(action.after))
		if result.IsError || string(body) != action.body {
			t.Errorf("%s: %q %s", action.name, body, result.Content)
		}
	}
}

func TestReplacedChangeIsLoggedOnce(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	for _, action := range changes() {
		f := changeFixture(t)
		f.afterDecision = func() { f.relink("a", "other") }
		var log bytes.Buffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
		result := f.call("fs", action.args)
		slog.SetDefault(previous)
		f.requireReplaced(action.name, result)
		var lines []string
		for _, line := range strings.Split(log.String(), "\n") {
			if strings.Contains(line, "module=tools.fs") {
				lines = append(lines, line)
			}
		}
		if len(lines) != 1 {
			t.Errorf("%s: %d lines:\n%s", action.name, len(lines), log.String())
			continue
		}
		for _, want := range []string{"decision=refused", "action=" + action.args["action"].(string), "operation_id=op", "read_path_class=replaced", "read_cause=", `effect="that place was not changed"`} {
			if !strings.Contains(lines[0], want) {
				t.Errorf("%s: no %s in %s", action.name, want, lines[0])
			}
		}
	}
}
