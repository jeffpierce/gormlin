package askuser

import (
	"errors"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"time"
	"unicode/utf8"
)

// validateMCPAnswer admits the three answers an MCP question has: the form
// sent (or the link agreed to), declined, or dismissed.
func validateMCPAnswer(answer Answer, question Question) error {
	if len(answer.Selected) != 0 || answer.Text != "" {
		return fmt.Errorf("ERR-ASK-USER-INVALID: an MCP server's question is answered with its form")
	}
	switch answer.Outcome {
	case OutcomeDeclined, OutcomeDismissed:
		if len(answer.Values) != 0 {
			return fmt.Errorf("ERR-ASK-USER-INVALID: declining or dismissing carries no form values")
		}
		return nil
	case OutcomeSubmitted:
	default:
		return fmt.Errorf("ERR-ASK-USER-INVALID: unsupported answer outcome for an MCP server's question")
	}
	if question.URL != "" {
		if len(answer.Values) != 0 {
			return fmt.Errorf("ERR-ASK-USER-INVALID: agreeing to open a link carries no form values")
		}
		return nil
	}
	fields := make(map[string]Field, len(question.Form))
	for _, field := range question.Form {
		fields[field.Name] = field
	}
	for name := range answer.Values {
		if _, ok := fields[name]; !ok {
			return fmt.Errorf("ERR-ASK-USER-INVALID: the form has no field %q", name)
		}
	}
	for _, field := range question.Form {
		value, present := answer.Values[field.Name]
		if !present {
			if field.Required {
				return fmt.Errorf("ERR-ASK-USER-INVALID: %s is required", fieldLabel(field))
			}
			continue
		}
		if err := checkFieldValue(field, value); err != nil {
			return fmt.Errorf("ERR-ASK-USER-INVALID: %s: %v", fieldLabel(field), err)
		}
	}
	return nil
}

// checkFieldValue checks one value against what its field states: kind,
// length, range, format and choice membership.
func checkFieldValue(field Field, value FieldValue) error {
	set := 0
	for _, has := range []bool{value.Text != nil, value.Number != nil, value.Bool != nil, value.Choices != nil} {
		if has {
			set++
		}
	}
	if set != 1 {
		return errors.New("exactly one value is required")
	}
	switch field.Kind {
	case FieldText:
		if value.Text == nil {
			return errors.New("a text value is required")
		}
		return checkText(field, *value.Text)
	case FieldNumber, FieldInteger:
		if value.Number == nil || math.IsNaN(*value.Number) || math.IsInf(*value.Number, 0) {
			return errors.New("a number is required")
		}
		number := *value.Number
		if field.Kind == FieldInteger && number != math.Trunc(number) {
			return errors.New("a whole number is required")
		}
		if field.Minimum != nil && number < *field.Minimum {
			return fmt.Errorf("must be at least %g", *field.Minimum)
		}
		if field.Maximum != nil && number > *field.Maximum {
			return fmt.Errorf("must be at most %g", *field.Maximum)
		}
	case FieldBoolean:
		if value.Bool == nil {
			return errors.New("yes or no is required")
		}
	case FieldChoice, FieldChoices:
		if value.Choices == nil {
			return errors.New("a choice is required")
		}
		return checkChoices(field, value.Choices)
	}
	return nil
}

func checkText(field Field, text string) error {
	if !utf8.ValidString(text) || len(text) > MaxFieldTextBytes {
		return fmt.Errorf("text must be valid and at most %d bytes", MaxFieldTextBytes)
	}
	length := utf8.RuneCountInString(text)
	if field.MinLength != nil && length < *field.MinLength {
		return fmt.Errorf("must be at least %d characters", *field.MinLength)
	}
	if field.MaxLength != nil && length > *field.MaxLength {
		return fmt.Errorf("must be at most %d characters", *field.MaxLength)
	}
	switch field.Format {
	case "email":
		if address, err := mail.ParseAddress(text); err != nil || address.Address != text {
			return errors.New("must be an email address")
		}
	case "uri":
		if parsed, err := url.Parse(text); err != nil || parsed.Scheme == "" {
			return errors.New("must be a full address with its scheme")
		}
	case "date":
		if _, err := time.Parse(time.DateOnly, text); err != nil {
			return errors.New("must be a date written YYYY-MM-DD")
		}
	case "date-time":
		if _, err := time.Parse(time.RFC3339, text); err != nil {
			return errors.New("must be a date and time written YYYY-MM-DDTHH:MM:SSZ")
		}
	}
	return nil
}

func checkChoices(field Field, picked []string) error {
	allowed := make(map[string]bool, len(field.Choices))
	for _, choice := range field.Choices {
		allowed[choice.Value] = true
	}
	seen := make(map[string]bool, len(picked))
	for _, value := range picked {
		if !allowed[value] || seen[value] {
			return errors.New("a choice is not one of the offered values")
		}
		seen[value] = true
	}
	if field.Kind == FieldChoice && len(picked) != 1 {
		return errors.New("pick exactly one")
	}
	if field.MinItems != nil && len(picked) < *field.MinItems {
		return fmt.Errorf("pick at least %d", *field.MinItems)
	}
	if field.MaxItems != nil && len(picked) > *field.MaxItems {
		return fmt.Errorf("pick at most %d", *field.MaxItems)
	}
	return nil
}
