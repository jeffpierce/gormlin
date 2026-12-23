package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// asWorker makes the calls those of a worker of astra, whose checkout stands
// for the operator's project. The rules are the ones set so far.
func (f *decidedFixture) asWorker(operator, checkout string) {
	f.grant = &seam.OperatorGrantSnapshot{PrincipalID: "local", StandingAgentID: "astra", ConversationID: "chat", PermissionCeiling: f.tier,
		PermissionTier: seam.ResolvedPermissionTier{Tier: f.tier, ConfigRevision: seam.ConfigRevisionInt(1)},
		SecurityRules:  f.rules, WorkspaceRoot: operator, ExecutionWorkspaceRoot: checkout}
}

// eachWorkerWalk is eachWalk for a worker whose checkout is work/secret. own is
// the folder that holds the operator's project.
func eachWorkerWalk(t *testing.T, check func(f *decidedFixture, action, own, operator string)) {
	eachWalk(t, func(f *decidedFixture, action string) {
		own := filepath.Join(filepath.Dir(f.project), "own")
		operator := filepath.Join(own, "operator")
		writeFixtureFile(f.t, filepath.Join(operator, "hidden.txt"), secretBody)
		writeFixtureFile(f.t, filepath.Join(operator, "pub", "ok.txt"), "needle ok")
		check(f, action, own, operator)
	})
}

// astra adds a rule for the operator's agent, which decides a worker's calls
// only at the place its checkout stands for.
func (f *decidedFixture) astra(subject, folder string, level seam.PermissionLevel) {
	f.rules = append(f.rules, seam.PermissionRule{Subject: subject, Agent: "astra", Scope: "path:" + folder, Level: level})
}

func TestWalkFromAboveACheckoutHonorsADenyAboveTheProject(t *testing.T) {
	eachWorkerWalk(t, func(f *decidedFixture, action, own, operator string) {
		f.rule("fs", own, seam.PermissionDeny)
		f.asWorker(operator, f.at("work/secret"))
		hidden := []string{"work/secret/hidden.txt", "work/secret/pub/ok.txt"}
		f.requireWalk(action, f.walk(action, "work"), 1, []string{"work/open.txt", "work/one.txt"}, hidden)
		f.rule("fs."+action, filepath.Join(operator, "pub"), seam.PermissionAlwaysAllow)
		f.asWorker(operator, f.at("work/secret"))
		f.requireWalk(action, f.walk(action, "work"), 1, []string{"work/open.txt", "work/secret/pub/ok.txt"}, hidden[:1])
	})
}

func TestWalkShowsACheckoutInAClosedFolder(t *testing.T) {
	eachWorkerWalk(t, func(f *decidedFixture, action, own, operator string) {
		f.astra("fs", f.at("work"), seam.PermissionDeny)
		f.asWorker(operator, f.at("work/secret"))
		shown, hidden := []string{"work/secret/hidden.txt", "work/secret/pub/ok.txt"}, []string{"work/open.txt", "work/one.txt"}
		f.requireWalk(action, f.walk(action, ""), 1, shown, hidden)
		// Closed at its own place too, but for one folder in it.
		f.astra("fs", own, seam.PermissionDeny)
		f.astra("fs."+action, filepath.Join(operator, "pub"), seam.PermissionAlwaysAllow)
		f.asWorker(operator, f.at("work/secret"))
		f.requireWalk(action, f.walk(action, ""), 1, shown[1:], append(hidden, shown[0]))
	})
}

// The operator's project need not have the folder the rule is about.
func TestWalkShowsAnAllowedPathOnlyTheCheckoutHas(t *testing.T) {
	eachWorkerWalk(t, func(f *decidedFixture, action, _, operator string) {
		writeFixtureFile(f.t, f.at("work/secret/new/made.txt"), "needle made")
		writeFixtureFile(f.t, f.at("work/secret/new/shut.txt"), secretBody)
		f.astra("fs", filepath.Join(operator, "new"), seam.PermissionDeny)
		f.astra("fs."+action, filepath.Join(operator, "new", "made.txt"), seam.PermissionAlwaysAllow)
		f.asWorker(operator, f.at("work/secret"))
		for _, start := range []string{"work", "work/secret"} {
			f.requireWalk(action, f.walk(action, start), 1, []string{"work/secret/hidden.txt", "work/secret/new/made.txt"}, []string{"work/secret/new/shut.txt"})
		}
	})
}

// A link in the closed folder is not taken for the folder the rule names.
func TestWalkDoesNotFollowALinkToAnAllowedPath(t *testing.T) {
	eachWorkerWalk(t, func(f *decidedFixture, action, own, operator string) {
		linkDir(f.t, f.outside, f.at("work/secret/way"))
		writeFixtureFile(f.t, filepath.Join(f.outside, "in", "far.txt"), secretBody)
		writeFixtureFile(f.t, filepath.Join(operator, "way", "in", "far.txt"), "needle")
		f.rule("fs", f.outside, seam.PermissionDeny)
		f.rule("fs", own, seam.PermissionDeny)
		f.rule("fs."+action, filepath.Join(operator, "way"), seam.PermissionAlwaysAllow)
		f.rule("fs."+action, filepath.Join(operator, "way", "in"), seam.PermissionAlwaysAllow)
		f.asWorker(operator, f.at("work/secret"))
		f.requireWalk(action, f.walk(action, "work"), 1, []string{"work/open.txt"}, []string{"work/secret/hidden.txt", "way/in/far.txt"})
	})
}

// On a volume that ignores letter case a rule, or the operator's project, can
// be spelled another way than the folder is; a direct call takes it for the same.
func TestWalkFindsAnAllowSpelledAnotherWay(t *testing.T) {
	eachWorkerWalk(t, func(f *decidedFixture, action, _, operator string) {
		if _, err := os.Stat(f.at("WORK")); err != nil {
			f.t.Skip("this volume minds letter case")
		}
		upper := func(path string) string {
			return filepath.Join(filepath.Dir(path), strings.ToUpper(filepath.Base(path)))
		}
		f.rule("fs", f.at("work/secret"), seam.PermissionDeny)
		f.rule("fs."+action, filepath.Join(upper(f.at("work/secret")), "pub"), seam.PermissionAlwaysAllow)
		f.requireWalk(action, f.walk(action, "work"), 1, []string{"work/open.txt", "work/secret/pub/ok.txt"}, []string{"work/secret/hidden.txt"})
		f.rule("fs."+action, upper(f.at("work/secret/pub")), seam.PermissionAlwaysAllow)
		if got := f.walk(action, "work"); len(got.Files)+len(got.Matches) != 3 {
			f.t.Errorf("two spellings of one folder: %s", got.raw)
		}
		f.rules = nil
		f.astra("fs", operator, seam.PermissionDeny)
		f.astra("fs."+action, filepath.Join(operator, "pub"), seam.PermissionAlwaysAllow)
		f.asWorker(upper(operator), f.at("work/secret"))
		f.requireWalk(action, f.walk(action, "work"), 1, []string{"work/open.txt", "work/secret/pub/ok.txt"}, []string{"work/secret/hidden.txt"})
	})
}
