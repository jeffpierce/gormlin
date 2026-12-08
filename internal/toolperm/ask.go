package toolperm

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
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

func cardOptions(subject, scope, agent string) []cardOption {
	rule := fmt.Sprintf("Saved rule: %s for %s on %s.", subject, agent, scope)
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
	fmt.Fprintf(&b, "\n\nAction: %s\nAgent: %s\nTarget: %s", req.Subject(), agentOrStar(req.Agent), previewScope(req.Scopes))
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
	options := cardOptions(v.GrantSubject, v.GrantScope, agentOrStar(req.Agent))
	if v.noConversationApproval {
		options = append(options[:1], options[2:]...)
	} else if b := v.conversationBinding; b != nil {
		if b.helper {
			options[1].option.Description = "For just this agent, its originating operator, and the shown targets. Until Gormlin stops; revoke in Admin."
		} else {
			options[1].option.Description = boundedOptionDescription("Until Gormlin stops, for " + b.scope + ". Never saved; revoke in Admin.")
		}
	}
	cardOpts := make([]askuser.Option, len(options))
	for i, o := range options {
		cardOpts[i] = o.option
	}
	askScope := v.GrantSubject + "\x00" + v.GrantScope
	if v.conversationBinding != nil {
		askScope += fmt.Sprintf("\x00%x", v.conversationBinding.key)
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
		"scopes", req.Scopes, "grant_scope", v.GrantScope,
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
		grant, err := a.addGrant(req, v.GrantSubject, v.GrantScope, v.conversationBinding)
		if err != nil {
			return Decision{Choice: choice}, err
		}
		a.log.Info("conversation grant added", "module", "tools", "receipt", true, "grant_id", grant.ID,
			"conversation_id", grant.ConversationID, "subject", grant.Subject, "scope", grant.Scope, "agent", grant.Agent)
		return Decision{Allowed: true, Choice: choice, ConversationGrantID: grant.ID}, nil
	case ChoiceAlways:
		if err := a.saveAlways(ctx, req, v); err != nil {
			return Decision{Choice: choice}, err
		}
		return Decision{Allowed: true, Choice: choice}, nil
	default:
		return Decision{Choice: ChoiceDeny, Reason: "the operator denied it"}, nil
	}
}

// saveAlways stores "Always allow" as a rule through the config authority, so
// it is a revision with a receipt like any other security change. A rule with
// the same subject, agent and scope has its level replaced.
func (a *Authority) saveAlways(ctx context.Context, req Request, v Verdict) error {
	view, err := a.deps.Config.ReadConfig(ctx)
	if err != nil {
		return fmt.Errorf("could not read settings to save the rule: %w", err)
	}
	rule := seam.PermissionRule{Subject: v.GrantSubject, Agent: agentOrStar(req.Agent), Scope: v.GrantScope, Level: seam.PermissionAlwaysAllow}
	next := seam.SecurityConfig{Sandboxes: view.Security.Sandboxes, Egress: view.Security.Egress}
	replaced := false
	for _, existing := range view.Security.Permissions {
		if existing.Subject == rule.Subject && existing.Agent == rule.Agent && existing.Scope == rule.Scope {
			existing.Level, replaced = rule.Level, true
		}
		next.Permissions = append(next.Permissions, existing)
	}
	if !replaced {
		next.Permissions = append(next.Permissions, rule)
	}
	receipt, err := a.deps.Config.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(),
		Patch: seam.ConfigPatch{Security: &next}, Source: "permission_card"})
	if err != nil {
		return fmt.Errorf("could not save the Always allow rule: %w", err)
	}
	if receipt.Outcome != "applied" {
		return fmt.Errorf("could not save the Always allow rule: %s", receipt.Message)
	}
	return nil
}
