package toolperm

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type randomCalls struct {
	*rand.Rand
	a        *Authority
	rules    []seam.PermissionRule
	snapshot *seam.OperatorGrantSnapshot
	scopes   []string
}

func (r *randomCalls) pick(from ...string) string { return from[r.IntN(len(from))] }

func (r *randomCalls) someRules() []seam.PermissionRule {
	var rules []seam.PermissionRule
	for range r.IntN(6) {
		rules = append(rules, seam.PermissionRule{Subject: r.pick("*", "fs", "fs.move", "fs.read"), Agent: r.pick("*", "chief", "worker"),
			Scope: r.pick(append(r.scopes, "*")...), Level: seam.PermissionLevel(r.pick(string(seam.PermissionDeny), string(seam.PermissionAsk), string(seam.PermissionAsk), string(seam.PermissionAlwaysAllow)))})
	}
	return rules
}

func (r *randomCalls) request(agent string, scopes ...string) Request {
	req := Request{Subjects: SubjectChain("fs", "move", "", ""), Agent: agent, Scopes: scopes}
	if agent != "" {
		req.ConversationID = agent + "-chat"
	}
	return req
}

// eachRandom makes rules, grants and an operator's grant for each round.
func eachRandom(t *testing.T, rounds uint64, check func(r *randomCalls)) {
	base := t.TempDir()
	at := func(path string) string { return "path:" + filepath.Join(base, filepath.FromSlash(path)) }
	for round := range rounds {
		r := &randomCalls{Rand: rand.New(rand.NewPCG(round, 7)), scopes: []string{at(""), at("p"), at("p/a"), at("p/a/1"), at("p/b"), at("q"), at("q/a"), at("q/b"), "mcp_server:x"}}
		r.rules = r.someRules()
		revision := uint64(1)
		r.a = &Authority{log: slog.New(slog.DiscardHandler), grants: map[string]Grant{}, boundGrants: map[string][32]byte{}, grantEpoch: "epoch",
			deps: Deps{Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: r.rules}, revision }}}
		for range r.IntN(3) {
			agent := r.pick("chief", "worker")
			if _, err := r.a.addGrant(Request{Agent: agent, ConversationID: agent + "-chat"}, r.pick("fs", "fs.move"), r.pick(r.scopes...), nil); err != nil {
				t.Fatal(err)
			}
		}
		snapshot := seam.OperatorGrantSnapshot{PrincipalID: "local", StandingAgentID: "chief", ConversationID: "chief-chat", PermissionCeiling: seam.PermissionTierFull,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, ConfigRevision: seam.ConfigRevisionInt(1)}}
		if r.IntN(3) == 0 {
			snapshot.WorkspaceRoot, snapshot.ExecutionWorkspaceRoot = filepath.Join(base, "q"), filepath.Join(base, "p")
		}
		var err error
		if r.snapshot, err = r.a.CaptureOperatorGrant(context.Background(), snapshot); err != nil {
			t.Fatal(err)
		}
		if r.IntN(2) == 0 { // the live rules and grants move on
			r.rules = r.someRules()
			if live := r.a.Grants(); len(live) > 0 {
				if err := r.a.Revoke(live[0].ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		check(r)
	}
}

func (r *randomCalls) combined(req Request) Verdict {
	return r.a.EvaluateCombinedOperatorGrant(context.Background(), r.snapshot, req, r.a.Evaluate(req))
}

// A call with one scope or none decides as before, down to its reason and what
// an answer would grant.
func TestOneScopeDecidesAsBefore(t *testing.T) {
	ctx, outcomes := context.Background(), map[string]int{}
	eachRandom(t, 900, func(r *randomCalls) {
		for range 3 {
			req := r.request(r.pick("chief", "worker", "worker", ""))
			if r.IntN(6) > 0 {
				req.Scopes = []string{r.pick(r.scopes...)}
			}
			same := func(what string, now, before Verdict) {
				t.Helper()
				if len(req.Scopes) == 1 && now.Scope != req.Scopes[0] {
					t.Fatalf("%s names the scope %q of %v", what, now.Scope, req.Scopes)
				}
				now.Scope, now.askRules = "", nil
				if now.Outcome == Deny && before.RuleKey == "" { // the operator's rule was not named
					now.RuleKey = ""
				}
				if !reflect.DeepEqual(now, before) {
					t.Fatalf("%s of %+v changed:\n%+v\nwas:\n%+v\nrules %+v", what, req, now, before, r.rules)
				}
				outcomes[what+" "+string(now.Outcome)+" "+now.Source]++
			}
			live := r.a.Evaluate(req)
			same("Evaluate", live, r.a.evaluateBefore(req))
			same("operator", r.a.EvaluateOperatorGrant(ctx, r.snapshot, req), r.a.operatorGrantBefore(ctx, r.snapshot, req))
			both := r.combined(req)
			same("combined", both, r.a.combinedGrantBefore(ctx, r.snapshot, req, r.a.evaluateBefore(req)))
			if both.HasBoundConversationApproval() {
				grants, err := r.a.addGrants(req, both)
				if err != nil || len(grants) != 1 {
					t.Fatalf("%v %v", grants, err)
				}
				same("approved", r.combined(req), r.a.combinedGrantBefore(ctx, r.snapshot, req, r.a.evaluateBefore(req)))
			}
		}
	})
	for _, want := range []string{"Evaluate allow default", "Evaluate allow rule", "Evaluate allow grant", "Evaluate ask rule", "Evaluate deny rule", "operator ask operator_grant",
		"operator allow operator_grant", "operator deny operator_grant", "operator deny operator_grant_revoked", "combined ask operator_grant", "approved allow operator_conversation_grant"} {
		if outcomes[want] < 8 {
			t.Errorf("%s only %d times: %v", want, outcomes[want], outcomes)
		}
	}
}

// Several scopes: the strictest of what each decides alone, naming it. One yes
// to an Ask is enough, whether for the conversation or to be saved.
func TestSeveralScopesTakeTheStrictestDecision(t *testing.T) {
	strictness := map[Outcome]int{Deny: 3, Ask: 2, Allow: 1}
	seen := map[string]int{}
	eachRandom(t, 900, func(r *randomCalls) {
		req := r.request(r.pick("chief", "worker"), r.pick(r.scopes...), r.pick(r.scopes...))
		for name, decide := range map[string]func(Request) Verdict{"Evaluate": r.a.Evaluate, "combined": r.combined,
			"operator": func(q Request) Verdict { return r.a.EvaluateOperatorGrant(context.Background(), r.snapshot, q) }} {
			first, second, both := decide(req.at(0)), decide(req.at(1)), decide(req)
			want := first
			if strictness[second.Outcome] > strictness[first.Outcome] {
				want = second
			}
			if both.Outcome != want.Outcome {
				t.Fatalf("%s: %s, alone %s and %s; %v rules %+v", name, both.Outcome, first.Outcome, second.Outcome, req.Scopes, r.rules)
			}
			if both.Outcome == Deny && !slices.ContainsFunc([]Verdict{first, second}, func(alone Verdict) bool {
				return alone.Outcome == Deny && alone.RuleKey == both.RuleKey && alone.Scope == both.Scope && alone.Reason == both.Reason
			}) {
				t.Fatalf("%s denied by %q on %q, want %q on %q", name, both.RuleKey, both.Scope, want.RuleKey, want.Scope)
			}
			seen[fmt.Sprint(name, " ", both.Outcome, " ", first.Outcome == second.Outcome)]++
			if both.Outcome != Ask || name == "operator" {
				continue
			}
			var asked []string
			for _, alone := range []Verdict{first, second} {
				if alone.Outcome == Ask && !slices.Contains(asked, alone.Scope) {
					asked = append(asked, alone.Scope)
				}
			}
			if both.Scope != previewScope(asked) {
				t.Fatalf("%s asks about %q, want %q", name, both.Scope, asked)
			}
			if !both.Answers(decide(req)) || first.Outcome != Ask && both.Answers(Verdict{Outcome: Ask, Source: both.Source, RuleKey: both.RuleKey, Scope: "path:elsewhere"}) {
				t.Fatalf("%s: what the yes counts for", name)
			}
			grants, err := r.a.addGrants(req, both)
			if err != nil {
				t.Fatal(err)
			}
			after := decide(req)
			if after.Outcome != Allow {
				t.Fatalf("%s: asked again after a yes for the conversation: %+v; was %+v", name, after, both)
			}
			if both.HasBoundConversationApproval() && after.ConversationApprovalID() != r.a.approvalID(both, grants) {
				t.Fatalf("%s: runs on approval %q, the answer gave %q", name, after.ConversationApprovalID(), r.a.approvalID(both, grants))
			}
			for _, grant := range grants {
				if err := r.a.Revoke(grant.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
	for _, name := range []string{"Evaluate", "combined", "operator"} {
		for _, outcome := range []Outcome{Allow, Ask, Deny} {
			if seen[fmt.Sprint(name, " ", outcome, " true")] < 8 {
				t.Errorf("%s %s too rare: %v", name, outcome, seen)
			}
		}
	}
}

// A full table takes neither end's grant.
func TestAnswerForTwoScopesIsGrantedWholeOrNotAtAll(t *testing.T) {
	a := &Authority{log: slog.New(slog.DiscardHandler), grants: map[string]Grant{}, boundGrants: map[string][32]byte{},
		deps: Deps{Security: func() (seam.SecurityConfig, uint64) {
			return seam.SecurityConfig{Permissions: []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "mcp_server:a", Level: seam.PermissionAsk}, {Subject: "fs", Agent: "*", Scope: "mcp_server:b", Level: seam.PermissionAsk}}}, 1
		}}}
	req := Request{Subjects: SubjectChain("fs", "move", "", ""), Agent: "chief", ConversationID: "chat", Scopes: []string{"mcp_server:a", "mcp_server:b"}}
	for i := range maxGrants - 1 {
		if _, err := a.addGrant(req, "fs.read", fmt.Sprint("mcp_server:", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.addGrants(req, a.Evaluate(req)); err == nil || len(a.Grants()) != maxGrants-1 {
		t.Errorf("%v, %d grants", err, len(a.Grants()))
	}
}
