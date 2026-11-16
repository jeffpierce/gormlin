package askuser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WaitMCP puts an MCP server's question to the person in the conversation
// whose tool call the server is serving, and waits like an agent's question:
// no timeout, until it is answered or the turn ends. requestKey names the
// server's request; one tool call may ask several questions, each its own.
func (s *Service) WaitMCP(ctx context.Context, id Identity, requestKey string, request MCPRequest) (Reply, error) {
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	if id.ConversationID == "" || id.OperationID == "" || id.ToolCallID == "" || requestKey == "" {
		return Reply{}, fmt.Errorf("ERR-ASK-USER-INVALID: the MCP question has no tool call to belong to")
	}
	if err := validateMCPRequest(request); err != nil {
		return Reply{}, err
	}
	q := Question{ID: seam.NewOpaqueID(), ConversationID: id.ConversationID, OperationID: id.OperationID,
		ToolCallID: id.ToolCallID, Question: request.Message, Options: []Option{}, MCPServer: request.Server,
		Form: append([]Field(nil), request.Fields...), URL: request.URL, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	return s.park(ctx, callKey(id)+"\x00mcp\x00"+requestKey, q, request.Check, false)
}

func validateMCPRequest(request MCPRequest) error {
	if err := validateRequestField("mcp_server", request.Server, MaxMCPServerNameChars, true); err != nil {
		return err
	}
	if err := validateRequestField("question", request.Message, MaxQuestionCharacters, true); err != nil {
		return err
	}
	if request.URL != "" {
		if len(request.Fields) != 0 {
			return fmt.Errorf("ERR-ASK-USER-INVALID: a link question carries no form")
		}
		return validateRequestField("url", request.URL, MaxMCPURLChars, true)
	}
	if len(request.Fields) > MaxFieldCount {
		return fmt.Errorf("ERR-ASK-USER-INVALID: form has %d fields; maximum is %d", len(request.Fields), MaxFieldCount)
	}
	seen := make(map[string]bool, len(request.Fields))
	for _, field := range request.Fields {
		if err := validateField(field); err != nil {
			return err
		}
		if seen[field.Name] {
			return fmt.Errorf("ERR-ASK-USER-INVALID: form field %q appears twice", field.Name)
		}
		seen[field.Name] = true
	}
	return nil
}

func validateField(field Field) error {
	if err := validateRequestField("field name", field.Name, MaxFieldNameChars, true); err != nil {
		return err
	}
	if err := validateRequestField("field title", field.Title, MaxFieldTitleChars, false); err != nil {
		return err
	}
	if err := validateRequestField("field description", field.Description, MaxFieldDescriptionChar, false); err != nil {
		return err
	}
	switch field.Kind {
	case FieldText, FieldNumber, FieldInteger, FieldBoolean:
		if len(field.Choices) != 0 {
			return fmt.Errorf("ERR-ASK-USER-INVALID: field %q of kind %s carries choices", field.Name, field.Kind)
		}
	case FieldChoice, FieldChoices:
		if len(field.Choices) == 0 || len(field.Choices) > MaxFieldChoiceCount {
			return fmt.Errorf("ERR-ASK-USER-INVALID: field %q needs 1 to %d choices", field.Name, MaxFieldChoiceCount)
		}
		for _, choice := range field.Choices {
			if !utf8.ValidString(choice.Value) || choice.Value == "" || utf8.RuneCountInString(choice.Value) > MaxFieldChoiceChars {
				return fmt.Errorf("ERR-ASK-USER-INVALID: field %q has a choice value that is empty or too long", field.Name)
			}
			if err := validateRequestField("choice label", choice.Label, MaxFieldChoiceChars, true); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("ERR-ASK-USER-INVALID: field %q has unsupported kind %q", field.Name, field.Kind)
	}
	if field.Default != nil {
		if err := checkFieldValue(field, *field.Default); err != nil {
			return fmt.Errorf("ERR-ASK-USER-INVALID: field %q default: %v", field.Name, err)
		}
	}
	return nil
}

// sameValues compares two submitted forms; JSON encoding orders map keys.
func sameValues(a, b map[string]FieldValue) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && string(left) == string(right)
}

func fieldLabel(field Field) string {
	if strings.TrimSpace(field.Title) != "" {
		return field.Title
	}
	return field.Name
}
