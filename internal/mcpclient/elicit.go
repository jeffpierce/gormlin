package mcpclient

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Protocol actions of an elicitation result.
const (
	elicitAccept  = "accept"
	elicitDecline = "decline"
	elicitCancel  = "cancel"
)

// elicit puts a server's question to the person in the conversation of the
// tool call it belongs to and maps the answer to the protocol's action: sent
// is accept, declined is decline, dismissed or a stopped turn is cancel. The
// question and answer go to the card and the server only, never to the model.
//
// A question the card cannot show as asked is declined with its cause in the
// receipt. An error means the request never reached the person (no
// conversation, no question owner); the caller states it to the server.
func (r *serverRequests) elicit(corr *correlation, receipt *requestReceipt, params *mcp.ElicitParams, order []string) (*mcp.ElicitResult, error) {
	if params == nil {
		receipt.finish("refused", "empty_request")
		return nil, errors.New("the question carried no parameters")
	}
	if corr.conversation == "" || corr.operation == "" || corr.toolCall == "" {
		receipt.finish("refused", "no_operator_conversation")
		return nil, errors.New(refusalSentence("no_operator_conversation"))
	}
	questions := r.questions()
	if questions == nil {
		receipt.finish("refused", "no_question_surface")
		return nil, errors.New(refusalSentence("no_question_surface"))
	}
	request, cause := elicitationRequest(r.server, params, order)
	receipt.detail("mcp client question shape", "mode", elicitationMode(params), "field_count", len(request.Fields),
		"field_names", fieldNames(request.Fields), "field_kinds", fieldKinds(request.Fields))
	if cause != "" {
		receipt.finish("refused", cause, "sent", elicitDecline)
		return &mcp.ElicitResult{Action: elicitDecline}, nil
	}
	id := askuser.Identity{ConversationID: corr.conversation, OperationID: corr.operation, ToolCallID: corr.toolCall}
	endAsking := corr.call.beginAsking()
	reply, err := questions.WaitMCP(corr.ctx, id, string(receipt.requestID), request)
	endAsking()
	if err != nil {
		if corr.ctx.Err() != nil {
			receipt.finish("cancelled", "turn_stopped", "sent", elicitCancel)
			return &mcp.ElicitResult{Action: elicitCancel}, nil
		}
		receipt.detail("mcp client question rejected by the question owner", "error", err.Error())
		receipt.finish("refused", "question_rejected", "sent", elicitDecline)
		return &mcp.ElicitResult{Action: elicitDecline}, nil
	}
	switch reply.Outcome {
	case askuser.OutcomeSubmitted:
		content := contentOf(request.Fields, reply.Values)
		receipt.finish("answered", "", "sent", elicitAccept, "value_count", len(content))
		result := &mcp.ElicitResult{Action: elicitAccept}
		if request.URL == "" {
			result.Content = content
		}
		return result, nil
	case askuser.OutcomeDeclined:
		receipt.finish("declined", "", "sent", elicitDecline)
		return &mcp.ElicitResult{Action: elicitDecline}, nil
	case askuser.OutcomeDismissed:
		receipt.finish("cancelled", "dismissed", "sent", elicitCancel)
		return &mcp.ElicitResult{Action: elicitCancel}, nil
	default:
		receipt.finish("cancelled", "turn_stopped", "sent", elicitCancel)
		return &mcp.ElicitResult{Action: elicitCancel}, nil
	}
}

func elicitationMode(params *mcp.ElicitParams) string {
	if params.Mode != "" {
		return params.Mode
	}
	if params.URL != "" || params.ElicitationID != "" {
		return "url"
	}
	return "form"
}

func fieldNames(fields []askuser.Field) []string {
	names := make([]string, len(fields))
	for i, field := range fields {
		names[i] = field.Name
	}
	return names
}

func fieldKinds(fields []askuser.Field) []string {
	kinds := make([]string, len(fields))
	for i, field := range fields {
		kinds[i] = string(field.Kind)
	}
	return kinds
}
