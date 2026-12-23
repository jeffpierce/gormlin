package toolperm

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Choice is what the operator picked on the card.
type Choice string

const (
	ChoiceOnce         Choice = "allow_once"
	ChoiceConversation Choice = "allow_conversation"
	ChoiceAlways       Choice = "always_allow"
	ChoiceDeny         Choice = "deny"
)

// Decision is the operator's answer to one Ask card.
type Decision struct {
	Allowed             bool
	Choice              Choice
	ConversationGrantID string
	RefusalCause        string
	// Reason is the operator's words or the refusal cause; it goes to the model.
	Reason string
}

type cardOption struct {
	choice Choice
	option askuser.Option
}

// cardOptions says what each answer covers: conversation and always are the
// scopes a grant and a saved rule would be about.
func cardOptions(subject, agent string, conversation, always []string) []cardOption {
	rule := fmt.Sprintf("Saved rule: %s for %s on %s.", subject, agent, scopeNames(always))
	scope := scopeNames(conversation)
	if len(rule) > askuser.MaxOptionDescriptionChars {
		rule = rule[:askuser.MaxOptionDescriptionChars-3] + "..."
	}
	return []cardOption{
		{ChoiceOnce, askuser.Option{Label: "Allow once", Description: "Run this call only."}},
		{ChoiceConversation, askuser.Option{Label: "Allow for this conversation",
			Description: boundedOptionDescription("Until Gormlin stops, for " + scope + ". Never saved; revoke in Admin.")}},
		{ChoiceAlways, askuser.Option{Label: "Always allow", Description: rule}},
		{ChoiceDeny, askuser.Option{Label: "Deny", Description: "Refuse it. Type your own reply instead to tell the agent why."}},
	}
}

// scopeNames names several scopes only where all of them fit an option. The
// question shows each one.
func scopeNames(scopes []string) string {
	names := strings.Join(scopes, " and ")
	switch {
	case len(scopes) < 2 || len(names) <= 150:
		return names
	case slices.Contains(scopes, "*"):
		return "* and each target you are asked about"
	}
	return "each target you are asked about"
}

func boundedOptionDescription(value string) string {
	if len(value) > askuser.MaxOptionDescriptionChars {
		return value[:askuser.MaxOptionDescriptionChars-3] + "..."
	}
	return value
}

func cardQuestion(req Request, v Verdict, intro string) string {
	var b strings.Builder
	if intro != "" {
		b.WriteString(intro)
	} else {
		b.WriteString("Allow this call?")
	}
	fmt.Fprintf(&b, "\n\nAction: %s\nAgent: %s\nTarget: %s", req.Subject(), agentOrStar(req.Agent), previewTargets(req, v))
	if req.Risk != "" {
		fmt.Fprintf(&b, "\nRisk: %s", req.Risk)
	}
	if v.Reason != "" {
		fmt.Fprintf(&b, "\nWhy you are asked: %s", v.Reason)
	}
	if req.Preview != "" {
		fmt.Fprintf(&b, "\n\nCall: %s", req.Preview)
	}
	return b.String()
}

// Ask raises the Ask card for a call whose verdict was Ask (or for an agent's
// own request) and records the operator's choice at the level they picked.
// It blocks until the operator answers, the turn is stopped, or ctx ends; the
// caller owns the operator-wait lifetime. An error means no decision was made.
func (a *Authority) Ask(ctx context.Context, req Request, v Verdict, intro string) (Decision, error) {
	started := time.Now()
	always := v.eachAsked(func(ask Verdict) string { return ask.GrantScope })
	conversation := v.eachAsked(func(ask Verdict) string {
		if b := ask.conversationBinding; b != nil {
			return b.scope
		}
		return ask.GrantScope
	})
	options := cardOptions(v.GrantSubject, agentOrStar(req.Agent), conversation, always)
	if v.noConversationApproval {
		options = append(options[:1], options[2:]...)
	} else if b := v.conversationBinding; b != nil && b.helper {
		options[1].option.Description = "For just this agent, its originating operator, and the shown targets. Until Gormlin stops; revoke in Admin."
	}
	cardOpts := make([]askuser.Option, len(options))
	for i, o := range options {
		cardOpts[i] = o.option
	}
	askScope := v.GrantSubject + "\x00" + v.GrantScope
	if v.conversationBinding != nil {
		askScope += fmt.Sprintf("\x00%x", v.conversationBinding.key)
	}
	for _, part := range v.parts { // the answer is for these rules at these scopes
		askScope += "\x00" + strings.Join([]string{string(part.Outcome), part.Source, part.RuleKey, part.Scope, part.GrantScope}, "\x00")
	}
	reply, err := a.deps.Questions.Wait(ctx, askuser.Identity{
		ConversationID: seam.OpaqueID(req.ConversationID), OperationID: seam.OpaqueID(req.OperationID),
		ToolCallID: fmt.Sprintf("%s#permission-%x", req.ToolCallID, sha256.Sum256([]byte(askScope))),
	}, askuser.Request{Question: cardQuestion(req, v, intro), Options: cardOpts})
	if err != nil {
		return Decision{}, err
	}
	decision, err := a.settle(ctx, req, v, options, reply)
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelWarn
		if errors.Is(err, context.Canceled) {
			level = slog.LevelInfo // the operator cancelled the wait
		}
	}
	a.log.Log(ctx, level, "tool permission asked", "module", "tools", "receipt", true,
		"operation_id", req.OperationID, "tool_call_id", req.ToolCallID, "conversation_id", req.ConversationID,
		"subject", req.Subject(), "agent", agentOrStar(req.Agent), "source", v.Source, "rule", v.RuleKey,
		"scopes", req.Scopes, "asked_scope", v.Scope, "grant_scope", strings.Join(always, ", "),
		"config_revision", v.Revision, "outcome", reply.Outcome, "choice", string(decision.Choice),
		"wait_ms", time.Since(started).Milliseconds(), "error", errText(err), "cause", decision.RefusalCause)
	return decision, err
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *Authority) settle(ctx context.Context, req Request, v Verdict, options []cardOption, reply askuser.Reply) (Decision, error) {
	switch reply.Outcome {
	case askuser.OutcomeTyped:
		return Decision{Choice: ChoiceDeny, Reason: "the operator declined and said: " + reply.Text}, nil
	case askuser.OutcomeDismissed:
		return Decision{Choice: ChoiceDeny, Reason: "the operator dismissed the permission card"}, nil
	case askuser.OutcomeSelected:
	default:
		return Decision{}, fmt.Errorf("the permission card was interrupted (%s) before the operator answered", reply.Outcome)
	}
	if len(reply.Selected) != 1 || reply.Selected[0] < 0 || reply.Selected[0] >= len(options) {
		return Decision{}, fmt.Errorf("the permission card returned an unusable selection %v", reply.Selected)
	}
	choice := options[reply.Selected[0]].choice
	switch choice {
	case ChoiceOnce:
		return Decision{Allowed: true, Choice: choice}, nil
	case ChoiceConversation:
		if b := v.conversationBinding; b != nil {
			if !a.deps.Questions.ClaimConversationApproval(reply.QuestionID) {
				return Decision{Choice: choice, RefusalCause: "conversation_approval_already_used", Reason: "That conversation approval was already used. Request a fresh approval before trying again."}, nil
			}
			_, revision := a.security()
			if b.revision != revision {
				return Decision{Choice: choice, RefusalCause: "operator_grant_revoked", Reason: "The operator’s permissions changed while this action waited. No action was taken."}, nil
			}
		}
		grants, err := a.addGrants(req, v)
		if err != nil {
			return Decision{Choice: choice}, err
		}
		for _, grant := range grants {
			a.log.Info("conversation grant added", "module", "tools", "receipt", true, "grant_id", grant.ID,
				"conversation_id", grant.ConversationID, "subject", grant.Subject, "scope", grant.Scope, "agent", grant.Agent)
		}
		return Decision{Allowed: true, Choice: choice, ConversationGrantID: a.approvalID(v, grants)}, nil
	case ChoiceAlways:
		saved, err := a.saveAlways(ctx, req, v)
		if err != nil {
			return Decision{Choice: choice}, err
		}
		if !saved {
			return Decision{Choice: choice, RefusalCause: "permission_rule_changed", Reason: "The operator’s permissions changed while this action waited. Nothing was saved and no action was taken."}, nil
		}
		return Decision{Allowed: true, Choice: choice}, nil
	default:
		return Decision{Choice: ChoiceDeny, Reason: "the operator denied it"}, nil
	}
}

// saveAlways stores "Always allow" as a rule through the config authority, so
// it is a revision with a receipt like any other security change. A rule with
// the same subject, agent and scope has its level replaced.
// Several scopes that ask are saved in one revision. It saves nothing and
// reports false when a rule came while the card was open that denies the call
// or asks what the card did not show: the answer would replace or outrank it.
func (a *Authority) saveAlways(ctx context.Context, req Request, v Verdict) (bool, error) {
	view, err := a.deps.Config.ReadConfig(ctx)
	if err != nil {
		return false, fmt.Errorf("could not read settings to save the rule: %w", err)
	}
	now := eachScope(req, func(one Request) Verdict { return a.evaluateScope(view.Security.Permissions, view.Revision, one) })
	if now.Outcome == Deny || now.Outcome == Ask && !v.Answers(now) {
		return false, nil
	}
	next := seam.SecurityConfig{Sandboxes: view.Security.Sandboxes, Egress: view.Security.Egress, Permissions: slices.Clone(view.Security.Permissions)}
	for _, scope := range v.eachAsked(func(ask Verdict) string { return ask.GrantScope }) {
		rule := seam.PermissionRule{Subject: v.GrantSubject, Agent: agentOrStar(req.Agent), Scope: scope, Level: seam.PermissionAlwaysAllow}
		replaced := false
		for i, existing := range next.Permissions {
			if existing.Subject == rule.Subject && existing.Agent == rule.Agent && existing.Scope == rule.Scope {
				next.Permissions[i].Level, replaced = rule.Level, true
			}
		}
		if !replaced {
			next.Permissions = append(next.Permissions, rule)
		}
	}
	receipt, err := a.deps.Config.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(),
		Patch: seam.ConfigPatch{Security: &next}, Source: "permission_card"})
	if err != nil {
		return false, fmt.Errorf("could not save the Always allow rule: %w", err)
	}
	if receipt.Outcome != "applied" {
		return false, fmt.Errorf("could not save the Always allow rule: %s", receipt.Message)
	}
	return true, nil
}
