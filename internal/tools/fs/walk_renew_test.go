package fs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type renewCase struct {
	name, rule string // the denied path, in the folder d
	prepare    func(s *swapFixture, project string)
	swap       func(s *swapFixture, project string)
	hidden     string
	links      bool
}

// project is where the rule is: the walked folder, or for a worker the
// operator's project its checkout stands for.
func renewCases() []renewCase {
	saveAnew := func(s *swapFixture, project string) {
		s.write("aside/new", hiddenBody)
		s.rename("aside/new", project+"/d/notes.txt")
	}
	newFolder := func(s *swapFixture, project string) {
		s.rename(project+"/d/secret", "aside-folder")
		s.write(project+"/d/secret/hidden.txt", hiddenBody)
	}
	fileForFolder := func(s *swapFixture, project string) {
		s.rename(project+"/d/secret", "aside-folder")
		s.write(project+"/d/secret", hiddenBody)
	}
	remove := func(s *swapFixture, project string) { s.check(os.Remove(s.at(project + "/d/notes.txt"))) }
	return []renewCase{
		{name: "a file saved anew", rule: "notes.txt", swap: saveAnew, hidden: "notes.txt"},
		{name: "a file saved anew in other letter case", rule: "NOTES.txt", swap: saveAnew, hidden: "notes.txt"},
		{name: "a new folder", rule: "secret", swap: newFolder, hidden: "secret"},
		{name: "a new folder in other letter case", rule: "Secret", swap: newFolder, hidden: "secret"},
		{name: "a file for a folder", rule: "secret", swap: fileForFolder, hidden: "secret"},
		{name: "a file for a folder in other letter case", rule: "Secret", swap: fileForFolder, hidden: "secret"},
		{name: "a file made", rule: "notes.txt", prepare: remove, swap: saveAnew, hidden: "notes.txt"},
		{name: "a file made in other letter case", rule: "NOTES.txt", prepare: remove, swap: saveAnew, hidden: "notes.txt"},
		{name: "a link to a file saved anew", rule: "../../far/notes.txt", links: true, hidden: "l.txt",
			prepare: func(s *swapFixture, _ string) {
				s.write("far/notes.txt", hiddenBody)
				s.check(os.Remove(s.at("x/d/notes.txt")))
				s.linkFile("far/notes.txt", "x/d/l.txt")
			},
			swap: func(s *swapFixture, _ string) {
				s.write("aside/new", hiddenBody)
				s.rename("aside/new", "far/notes.txt")
			}},
	}
}

// Another program puts something new at a denied path after the walk began and
// before it judges the entry. A direct call is denied, so the walk leaves it out.
func TestRuledWalkAsksAboutWhatIsNewAtADeniedPath(t *testing.T) {
	for _, test := range renewCases() {
		for _, who := range []string{"agent", "worker", "worker with a linked project"} {
			for _, tier := range []seam.PermissionTier{seam.PermissionTierPlan, seam.PermissionTierProject, seam.PermissionTierFull} {
				for _, action := range []string{"list", "search"} {
					if test.links && (who != "agent" || tier == seam.PermissionTierProject) {
						continue
					}
					t.Run(strings.Join([]string{test.name, who, string(tier), action}, "/"), func(t *testing.T) {
						s := newSwapFixture(t)
						if test.links {
							s.needFileLinks()
						}
						project := "x"
						for _, name := range []string{"notes.txt", "secret/hidden.txt"} {
							body := "needle"
							if strings.HasPrefix(name, test.hidden) {
								body = hiddenBody
							}
							s.write("x/d/"+name, body)
						}
						if who != "agent" {
							project = "../own"
							s.write("../own/d/notes.txt", "")
							s.write("../own/d/secret/hidden.txt", "")
						}
						if test.prepare != nil {
							test.prepare(s, project)
						}
						s.rule("fs", project+"/d/"+test.rule, seam.PermissionDeny)
						switch who {
						case "worker":
							s.asWorker(project, "x")
						case "worker with a linked project":
							s.link(project, "../alias")
							s.asWorker("../alias", "x")
						}
						testHookBeforeEnumerate = func(path string) {
							if path == s.at("x/d") {
								testHookBeforeEnumerate = nil
								test.swap(s, project)
							}
						}
						t.Cleanup(func() { testHookBeforeEnumerate = nil })
						args := map[string]any{"action": action, "directory": "x", "pattern": "**/*"}
						if action == "search" {
							args["pattern"] = "."
						}
						result := s.call(tier, args)
						if testHookBeforeEnumerate != nil {
							t.Fatalf("nothing was put there: %s", result.Content)
						}
						// Where letter case matters the rule names another path, and a direct call goes through.
						if direct := s.call(tier, map[string]any{"action": "search", "directory": "x/d/" + test.hidden, "pattern": "."}); !direct.IsError {
							if !strings.Contains(test.name, "letter case") {
								t.Fatalf("a direct call is not denied: %s", direct.Content)
							}
							if !strings.Contains(result.Content, test.hidden) {
								t.Errorf("%s is left out, and a direct call reads it: %s", test.hidden, result.Content)
							}
							return
						}
						checkSwapped(t, result.Content, swapCase{shown: []string{"keep.txt", "open.txt", "seen.txt"},
							hidden: []string{test.hidden}, denied: 1, still: true})
					})
				}
			}
		}
	}
}

// asWorker makes the calls those of a worker whose checkout stands for the
// operator's project. The rules are the ones set so far.
func (s *swapFixture) asWorker(operator, checkout string) {
	s.grant = &seam.OperatorGrantSnapshot{PrincipalID: "local", StandingAgentID: "astra", ConversationID: "chat", PermissionCeiling: seam.PermissionTierFull,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: seam.ConfigRevisionInt(1)},
		SecurityRules:  s.rules, WorkspaceRoot: filepath.Clean(s.at(operator)), ExecutionWorkspaceRoot: s.at(checkout)}
}

func grantStands(context.Context, *seam.OperatorGrantSnapshot) error { return nil }
