package askuser

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func validText(value string, max int, required bool) bool {
	return utf8.ValidString(value) && len(value) <= max && (!required || strings.TrimSpace(value) != "")
}

func validateRequest(request Request) error {
	if err := validateRequestField("question", request.Question, MaxQuestionCharacters, true); err != nil {
		return err
	}
	if request.FreeformOnly && (len(request.Options) != 0 || request.Multiple) {
		return fmt.Errorf("ERR-ASK-USER-INVALID: freeform-only questions cannot include choices or multiple selection")
	}
	if !request.FreeformOnly && (len(request.Options) < 2 || len(request.Options) > 4) {
		return fmt.Errorf("ERR-ASK-USER-INVALID: provide 2 to 4 choices")
	}
	if err := validateRequestField("suggested_answer", request.SuggestedAnswer, MaxSuggestedAnswerChars, false); err != nil {
		return err
	}
	seen := make(map[string]int)
	for index, option := range request.Options {
		if err := validateRequestField(fmt.Sprintf("options[%d].label", index), option.Label, MaxOptionLabelCharacters, true); err != nil {
			return err
		}
		if err := validateRequestField(fmt.Sprintf("options[%d].description", index), option.Description, MaxOptionDescriptionChars, false); err != nil {
			return err
		}
		label := strings.TrimSpace(option.Label)
		key := strings.ToLower(label)
		if first, duplicate := seen[key]; duplicate {
			return fmt.Errorf("ERR-ASK-USER-INVALID: options[%d].label duplicates options[%d].label", index, first)
		}
		seen[key] = index
	}
	return nil
}

func validateRequestField(field, value string, maxCharacters int, required bool) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("ERR-ASK-USER-INVALID: %s must be valid UTF-8", field)
	}
	characters := utf8.RuneCountInString(value)
	if characters > maxCharacters {
		return fmt.Errorf("ERR-ASK-USER-INVALID: %s is %d characters; maximum is %d", field, characters, maxCharacters)
	}
	if required && strings.TrimSpace(value) == "" {
		return fmt.Errorf("ERR-ASK-USER-INVALID: %s must not be blank", field)
	}
	return nil
}

func validateAnswer(answer Answer, question Question) error {
	if answer.QuestionID != question.ID || answer.CommandID == "" {
		return fmt.Errorf("ERR-ASK-USER-INVALID: exact question and command IDs are required")
	}
	if question.MCPServer != "" {
		return validateMCPAnswer(answer, question)
	}
	if len(answer.Values) != 0 {
		return fmt.Errorf("ERR-ASK-USER-INVALID: form values answer only an MCP server's question")
	}
	switch answer.Outcome {
	case OutcomeSelected:
		if answer.Text != "" || len(answer.Selected) == 0 || (!question.Multiple && len(answer.Selected) != 1) || len(answer.Selected) > len(question.Options) {
			return fmt.Errorf("ERR-ASK-USER-INVALID: selected answer has invalid choices")
		}
		seen := make(map[int]bool)
		for _, index := range answer.Selected {
			if index < 0 || index >= len(question.Options) || seen[index] {
				return fmt.Errorf("ERR-ASK-USER-INVALID: selected choice index is invalid")
			}
			seen[index] = true
		}
	case OutcomeTyped:
		if len(answer.Selected) != 0 || !validText(answer.Text, 8192, !question.Secret) || (question.Secret && answer.Text == "") {
			return fmt.Errorf("ERR-ASK-USER-INVALID: typed answer must be nonblank and at most 8192 bytes")
		}
	case OutcomeDismissed:
		if len(answer.Selected) != 0 || answer.Text != "" {
			return fmt.Errorf("ERR-ASK-USER-INVALID: dismissal carries no answer")
		}
	default:
		return fmt.Errorf("ERR-ASK-USER-INVALID: unsupported answer outcome")
	}
	return nil
}
