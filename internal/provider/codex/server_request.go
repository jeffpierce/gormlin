package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type userInputRequest struct {
	ItemID     string `json:"itemId"`
	ThreadID   string `json:"threadId"`
	TurnID     string `json:"turnId"`
	IsBlocking bool   `json:"isBlocking"`
	Questions  []struct {
		ID       string `json:"id"`
		Header   string `json:"header"`
		Question string `json:"question"`
		IsOther  bool   `json:"isOther"`
		IsSecret bool   `json:"isSecret"`
		Options  []struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"options"`
	} `json:"questions"`
}

type userInputResult struct {
	Answers map[string]struct {
		Answers []string `json:"answers"`
	} `json:"answers"`
}

type askUserResult struct {
	Outcome string   `json:"outcome"`
	Labels  []string `json:"labels"`
	Text    string   `json:"text"`
}

// answerUserInput translates Codex's blocking request through the accepted
// dispatch's existing ask_user handler. It never chooses or fabricates an
// answer; a nil result means the live operator path cannot represent it.
func answerUserInput(ctx context.Context, req seam.DispatchRequest, params json.RawMessage) (any, bool, error) {
	var input userInputRequest
	if reason := userInputSupportReason(params, req.HostTools); reason != "" {
		return nil, false, nil
	}
	if err := json.Unmarshal(params, &input); err != nil {
		return nil, false, nil
	}
	result := userInputResult{Answers: make(map[string]struct {
		Answers []string `json:"answers"`
	}, len(input.Questions))}
	for _, question := range input.Questions {
		if question.IsSecret {
			options := make([]seam.SecretInputOption, len(question.Options))
			for i, option := range question.Options {
				options[i] = seam.SecretInputOption{Label: option.Label, Description: option.Description}
			}
			answer, err := req.HostTools.SecretInput(ctx, string(seam.NewOpaqueID()), seam.SecretInputQuestion{
				Question: question.Header + ": " + question.Question, Options: options,
			})
			if err != nil {
				return nil, true, err
			}
			var values []string
			switch answer.Outcome {
			case "selected":
				values = append(values, answer.Labels...)
			case "typed":
				values = []string{answer.Text}
			case "dismissed", "interrupted":
			default:
				return nil, true, errors.New("secure operator answer outcome unavailable")
			}
			result.Answers[question.ID] = struct {
				Answers []string `json:"answers"`
			}{Answers: values}
			continue
		}
		options := make([]struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		}, len(question.Options))
		for i, label := range question.Options {
			if label.Label == "" || len(label.Label) > 80 || len(label.Description) > 240 {
				return nil, false, nil
			}
			options[i].Label, options[i].Description = label.Label, label.Description
		}
		args, err := json.Marshal(struct {
			Question     string `json:"question"`
			Options      any    `json:"options"`
			FreeformOnly bool   `json:"freeform_only,omitempty"`
		}{Question: question.Header + ": " + question.Question, Options: options, FreeformOnly: len(options) == 0})
		if err != nil {
			return nil, true, err
		}
		callID := seam.NewOpaqueID()
		toolResult, err := req.HostTools.Execute(ctx, seam.ToolCall{ID: callID, Name: "ask_user", Arguments: args})
		if err != nil {
			return nil, true, err
		}
		var answer askUserResult
		if !toolResult.IsError && !decodeAskUserResult(toolResult.Content, &answer) {
			return nil, true, fmt.Errorf("codex: operator answer shape unavailable")
		}
		var values []string
		switch answer.Outcome {
		case "selected":
			values = append(values, answer.Labels...)
		case "typed":
			if answer.Text != "" {
				values = []string{answer.Text}
			}
		case "dismissed", "interrupted":
		default:
			return nil, true, fmt.Errorf("codex: operator answer outcome unavailable")
		}
		result.Answers[question.ID] = struct {
			Answers []string `json:"answers"`
		}{Answers: values}
	}
	return result, true, nil
}

func hasAskUser(definitions []seam.ToolDefinition) bool {
	for _, definition := range definitions {
		if definition.Name == "ask_user" {
			return true
		}
	}
	return false
}

func userInputSupportReason(params json.RawMessage, host *seam.HostToolControl) string {
	var input userInputRequest
	if json.Unmarshal(params, &input) != nil {
		return "invalid_request_shape"
	}
	if input.ItemID == "" || input.ThreadID == "" || input.TurnID == "" || len(input.Questions) == 0 {
		return "incomplete_request"
	}
	if host == nil || host.Execute == nil || host.WaitForOperator == nil || !host.WaitForOperator("ask_user") || !hasAskUser(host.Definitions) {
		return "ask_user_unavailable"
	}
	seen := make(map[string]bool, len(input.Questions))
	for _, question := range input.Questions {
		if question.IsSecret && host.SecretInput == nil {
			return "secret_input_requires_secure_ui"
		}
		if question.ID == "" || question.Question == "" || seen[question.ID] {
			return "incomplete_question"
		}
		seen[question.ID] = true
		if len(question.Options) != 0 && (len(question.Options) < 2 || len(question.Options) > 4) {
			return "option_count_unsupported_by_ask_user"
		}
		for _, option := range question.Options {
			if option.Label == "" || len(option.Label) > 80 || len(option.Description) > 240 {
				return "option_text_unsupported_by_ask_user"
			}
		}
	}
	return ""
}

func decodeAskUserResult(content seam.Content, out *askUserResult) bool {
	for _, block := range content.Blocks {
		if len(block.Data) > 0 && json.Unmarshal(block.Data, out) == nil {
			return true
		}
		if block.Text != "" && json.Unmarshal([]byte(block.Text), out) == nil {
			return true
		}
	}
	return false
}

func (a *Adapter) observeServerRequest(log *slog.Logger, evidence []seam.Evidence, msg InboundMessage) []seam.Evidence {
	decision := msg.Decision
	if decision == "" {
		decision = "unhandled_request_preserved"
	}
	log.Info("codex: server request observed", "method", msg.Method, "answered", msg.Answered, "decision", decision)
	return append(evidence, nativeEvidence("server_request:"+decision))
}

func (a *Adapter) routeServerRequest(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, evidence []seam.Evidence, msg InboundMessage) []seam.Evidence {
	if msg.Answered {
		return a.observeServerRequest(log, evidence, msg)
	}
	if msg.Reply != nil && msg.Method == appserver.ReqMCPElicitation {
		msg.Decision = answerElicitation(ctx, log, req, msg)
		msg.Answered = true
	} else if msg.Reply != nil && appserver.IsDeferredServerRequest(msg.Method) && msg.Method != appserver.ReqToolRequestUserInput {
		msg.Decision = answerNativeApproval(ctx, log, req, msg)
		msg.Answered = true
	} else if msg.Method == "item/tool/requestUserInput" && msg.Reply != nil {
		if reason := userInputSupportReason(msg.Params, req.HostTools); reason != "" {
			msg.Decision = "capability_error_" + reason
			msg.Answered = true
			msg.Reply(nil, errors.New("operator input capability unavailable"))
			log.Warn("codex: requestUserInput cannot be shown by the current operator control", "method", msg.Method, "cause_type", reason)
			return a.observeServerRequest(log, evidence, msg)
		}
		var input userInputRequest
		_ = json.Unmarshal(msg.Params, &input)
		if !input.IsBlocking {
			msg.Decision = "operator_prompted_nonblocking"
			log.Info("codex: nonblocking operator input prompt dispatched", "method", msg.Method, "questions", len(input.Questions))
			go func() {
				answer, supported, err := answerUserInput(ctx, req, msg.Params)
				if supported {
					if err != nil {
						log.Warn("codex: nonblocking operator input could not be completed", "method", msg.Method, "cause_type", "ask_user_failed")
					}
					msg.Reply(answer, err)
				}
			}()
			return a.observeServerRequest(log, evidence, msg)
		}
		answer, supported, answerErr := answerUserInput(ctx, req, msg.Params)
		if supported {
			msg.Reply(answer, answerErr)
			msg.Answered, msg.Decision = true, "operator_answered"
			if answerErr != nil {
				msg.Decision = "operator_request_failed"
				log.Warn("codex: operator input could not be completed", "method", msg.Method, "cause_type", "ask_user_failed")
			}
		}
	} else if msg.Method == "item/tool/requestUserInput" {
		msg.Decision = userInputSupportReason(msg.Params, req.HostTools)
		if msg.Decision == "" {
			msg.Decision = "reply_transport_unavailable"
		}
		log.Warn("codex: requestUserInput reply path unavailable", "method", msg.Method, "cause_type", msg.Decision)
	}
	return a.observeServerRequest(log, evidence, msg)
}
