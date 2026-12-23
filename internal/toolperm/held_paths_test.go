package toolperm

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A held path is decided by the rule that needs the link. The question about it
// is for one call: a saved answer for the call's action could not stand for a
// rule on another one.
func TestHeldPathIsDecidedByItsRule(t *testing.T) {
	rule := func(subject, agent, path string, level seam.PermissionLevel) seam.PermissionRule {
		return seam.PermissionRule{Subject: subject, Agent: agent, Scope: "path:" + path, Level: level}
	}
	private, link := t.TempDir(), t.TempDir()
	read := func(level seam.PermissionLevel) seam.PermissionRule { return rule("fs.read", "*", private, level) }
	mayDelete := rule("fs.delete", "sandy", private, seam.PermissionAlwaysAllow)
	for name, test := range map[string]struct {
		rules []seam.PermissionRule
		want  Outcome
	}{
		"deny":              {[]seam.PermissionRule{read(seam.PermissionDeny), mayDelete}, Deny},
		"ask":               {[]seam.PermissionRule{read(seam.PermissionAsk), mayDelete}, Ask},
		"another agent":     {[]seam.PermissionRule{rule("fs.read", "astra", private, seam.PermissionDeny)}, Allow},
		"allowed the agent": {[]seam.PermissionRule{read(seam.PermissionDeny), rule("fs.read", "sandy", private, seam.PermissionAlwaysAllow)}, Allow},
	} {
		req := Request{Subjects: SubjectChain("fs", "delete", "", ""), Agent: "sandy", ConversationID: "chat", OperationID: "op", ToolCallID: name,
			Scopes: []string{"path:" + link}, Held: []HeldPath{{Subject: "fs.read", Rule: private, Path: private}}}
		questions := askuser.New()
		a, err := New(Deps{Questions: questions, Config: struct{ seam.ConfigControl }{}, Security: func() (seam.SecurityConfig, uint64) {
			return seam.SecurityConfig{Permissions: test.rules}, 1
		}})
		if err != nil {
			t.Fatal(err)
		}
		for _, subject := range []string{"fs.delete", "fs.read"} { // a grant ends, and the link would stay gone
			if _, err := a.addGrant(req, subject, "path:"+private, nil); err != nil {
				t.Fatal(err)
			}
		}
		live := a.Evaluate(req)
		grant := &seam.OperatorGrantSnapshot{StandingAgentID: "sandy", ConversationID: "chat", SecurityRules: test.rules}
		combined := a.EvaluateCombinedOperatorGrant(context.Background(), grant, req, live)
		if live.Outcome != test.want || combined.Outcome != test.want {
			t.Errorf("%s: %+v, for an operator %+v", name, live, combined)
		}
		if test.want != Ask {
			continue
		}
		for _, verdict := range []Verdict{live, combined} {
			if !live.Answers(verdict) || !verdict.Answers(live) {
				t.Errorf("one answer does not count for %+v", verdict)
			}
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			asked := make(chan struct{})
			go func() { defer close(asked); _, _ = a.Ask(ctx, req, verdict, "") }()
			for len(questions.Pending()) == 0 && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
			}
			var labels []string
			for _, question := range questions.Pending() {
				for _, option := range question.Options {
					labels = append(labels, option.Label)
				}
			}
			if len(labels) != 2 || labels[0] != "Allow once" || labels[1] != "Deny" {
				t.Errorf("the card offers %q", labels)
			}
			stop()
			<-asked
			req.ToolCallID += " again"
		}
	}
}
