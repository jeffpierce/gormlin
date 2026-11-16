package mcpclient

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jeffpierce/gormlin/internal/askuser"
)

// Text formats a requested schema may name for a text field.
var textFormats = map[string]bool{"email": true, "uri": true, "date": true, "date-time": true}

// stringField reads a string property: a plain text field, a single choice
// from "enum" (labelled by the older "enumNames" when present), or a single
// choice from "oneOf" entries that each pair a const value with a title.
func stringField(field *askuser.Field, property *jsonschema.Schema) string {
	switch {
	case len(property.Enum) > 0:
		field.Kind = askuser.FieldChoice
		labels, _ := property.Extra["enumNames"].([]any)
		if labels != nil && len(labels) != len(property.Enum) {
			return "field_choice_labels_mismatch"
		}
		for i, raw := range property.Enum {
			value, ok := raw.(string)
			if !ok {
				return "field_choice_not_text"
			}
			label := value
			if labels != nil {
				if label, ok = labels[i].(string); !ok {
					return "field_choice_not_text"
				}
			}
			field.Choices = append(field.Choices, askuser.FieldChoiceOption{Value: value, Label: label})
		}
	case len(property.OneOf) > 0:
		field.Kind = askuser.FieldChoice
		choices, cause := titledChoices(property.OneOf)
		if cause != "" {
			return cause
		}
		field.Choices = choices
	default:
		field.Kind = askuser.FieldText
		if property.Format != "" && !textFormats[property.Format] {
			return "field_format_unsupported"
		}
		field.Format, field.MinLength, field.MaxLength = property.Format, property.MinLength, property.MaxLength
	}
	if len(property.Default) > 0 {
		var text string
		if json.Unmarshal(property.Default, &text) != nil || len(text) > askuser.MaxFieldTextBytes {
			return "field_default_invalid"
		}
		if field.Kind == askuser.FieldChoice {
			field.Default = &askuser.FieldValue{Choices: []string{text}}
		} else {
			field.Default = &askuser.FieldValue{Text: &text}
		}
	}
	return choiceBounds(field)
}

// choicesField reads an array property: several choices from items.enum, or
// from items.anyOf entries that pair a const value with a title.
func choicesField(field *askuser.Field, property *jsonschema.Schema) string {
	items := property.Items
	if items == nil {
		return "field_kind_unsupported"
	}
	field.Kind = askuser.FieldChoices
	field.MinItems, field.MaxItems = property.MinItems, property.MaxItems
	switch {
	case items.Type == "string" && len(items.Enum) > 0:
		for _, raw := range items.Enum {
			value, ok := raw.(string)
			if !ok {
				return "field_choice_not_text"
			}
			field.Choices = append(field.Choices, askuser.FieldChoiceOption{Value: value, Label: value})
		}
	case items.Type == "" && len(items.AnyOf) > 0:
		choices, cause := titledChoices(items.AnyOf)
		if cause != "" {
			return cause
		}
		field.Choices = choices
	default:
		return "field_kind_unsupported"
	}
	if len(property.Default) > 0 {
		var picked []string
		if json.Unmarshal(property.Default, &picked) != nil {
			return "field_default_invalid"
		}
		field.Default = &askuser.FieldValue{Choices: picked}
	}
	return choiceBounds(field)
}

func titledChoices(entries []*jsonschema.Schema) ([]askuser.FieldChoiceOption, string) {
	out := make([]askuser.FieldChoiceOption, 0, len(entries))
	for _, entry := range entries {
		if entry == nil || entry.Const == nil {
			return nil, "field_choice_without_value"
		}
		value, ok := (*entry.Const).(string)
		if !ok || value == "" || strings.TrimSpace(entry.Title) == "" {
			return nil, "field_choice_without_value"
		}
		out = append(out, askuser.FieldChoiceOption{Value: value, Label: entry.Title})
	}
	return out, ""
}

func choiceBounds(field *askuser.Field) string {
	if field.Kind != askuser.FieldChoice && field.Kind != askuser.FieldChoices {
		return ""
	}
	if len(field.Choices) == 0 || len(field.Choices) > askuser.MaxFieldChoiceCount {
		return "field_choice_count_over_bound"
	}
	for _, choice := range field.Choices {
		if choice.Value == "" || utf8.RuneCountInString(choice.Value) > askuser.MaxFieldChoiceChars ||
			strings.TrimSpace(choice.Label) == "" || utf8.RuneCountInString(choice.Label) > askuser.MaxFieldChoiceChars {
			return "field_choice_text_over_bound"
		}
	}
	return ""
}

// contentOf is the protocol's content for a submitted form: each answered
// field's value in the JSON type its schema asks for.
func contentOf(fields []askuser.Field, values map[string]askuser.FieldValue) map[string]any {
	content := make(map[string]any, len(values))
	for _, field := range fields {
		value, ok := values[field.Name]
		if !ok {
			continue
		}
		switch field.Kind {
		case askuser.FieldText:
			if value.Text != nil {
				content[field.Name] = *value.Text
			}
		case askuser.FieldNumber, askuser.FieldInteger:
			// A whole float64 encodes without a fraction and validates as an integer.
			if value.Number != nil {
				content[field.Name] = *value.Number
			}
		case askuser.FieldBoolean:
			if value.Bool != nil {
				content[field.Name] = *value.Bool
			}
		case askuser.FieldChoice:
			if len(value.Choices) == 1 {
				content[field.Name] = value.Choices[0]
			}
		case askuser.FieldChoices:
			picked := make([]any, len(value.Choices))
			for i, choice := range value.Choices {
				picked[i] = choice
			}
			content[field.Name] = picked
		}
	}
	return content
}
