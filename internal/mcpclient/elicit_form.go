package mcpclient

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// elicitationRequest turns a server's question into the card's question. A
// form field becomes one of the kinds the protocol defines for a requested
// schema (text with its format, number, integer, yes/no, one choice, several
// choices); anything else, or text over its bound, returns the cause it is
// declined for. The card is never given a guess at what the server meant.
func elicitationRequest(server string, params *mcp.ElicitParams, order []string) (askuser.MCPRequest, string) {
	request := askuser.MCPRequest{Server: server, Message: params.Message}
	if strings.TrimSpace(params.Message) == "" {
		return request, "blank_message"
	}
	if utf8.RuneCountInString(params.Message) > askuser.MaxQuestionCharacters {
		return request, "message_over_bound"
	}
	switch elicitationMode(params) {
	case "url":
		if params.RequestedSchema != nil {
			return request, "link_question_with_form"
		}
		parsed, err := url.Parse(params.URL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return request, "link_not_http"
		}
		if utf8.RuneCountInString(params.URL) > askuser.MaxMCPURLChars {
			return request, "link_over_bound"
		}
		request.URL = params.URL
		return request, ""
	case "form":
	default:
		return request, "unsupported_mode"
	}
	if params.URL != "" {
		return request, "form_question_with_link"
	}
	if params.RequestedSchema == nil {
		return request, ""
	}
	encoded, err := json.Marshal(params.RequestedSchema)
	if err != nil {
		return request, "schema_unreadable"
	}
	var schema *jsonschema.Schema
	if err := json.Unmarshal(encoded, &schema); err != nil || schema == nil {
		return request, "schema_unreadable"
	}
	if schema.Type != "" && schema.Type != "object" || len(schema.Types) != 0 {
		return request, "schema_not_object"
	}
	if len(schema.Properties) > askuser.MaxFieldCount {
		return request, "too_many_fields"
	}
	required := make(map[string]bool, len(schema.Required))
	for _, name := range schema.Required {
		if _, ok := schema.Properties[name]; !ok {
			return request, "required_field_missing"
		}
		required[name] = true
	}
	for _, name := range propertyOrder(order, schema.Properties) {
		field, cause := formField(name, schema.Properties[name], required[name])
		if cause != "" {
			return request, cause
		}
		request.Fields = append(request.Fields, field)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return request, "schema_unresolvable"
	}
	fields := request.Fields
	// The answer is checked against the server's own schema before the card
	// accepts it, so a constraint the card does not show is still met.
	request.Check = func(values map[string]askuser.FieldValue) error {
		return resolved.Validate(contentOf(fields, values))
	}
	return request, ""
}

// propertyOrder lists the properties in the order the server wrote them when
// that order was observed, then any others by name.
func propertyOrder(observed []string, properties map[string]*jsonschema.Schema) []string {
	out := make([]string, 0, len(properties))
	seen := make(map[string]bool, len(properties))
	for _, name := range observed {
		if _, ok := properties[name]; ok && !seen[name] {
			out, seen[name] = append(out, name), true
		}
	}
	rest := make([]string, 0, len(properties))
	for name := range properties {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func formField(name string, property *jsonschema.Schema, required bool) (askuser.Field, string) {
	field := askuser.Field{Name: name, Required: required}
	if property == nil {
		return field, "field_without_schema"
	}
	if utf8.RuneCountInString(name) > askuser.MaxFieldNameChars || strings.TrimSpace(name) == "" {
		return field, "field_name_over_bound"
	}
	field.Title, field.Description = property.Title, property.Description
	if utf8.RuneCountInString(field.Title) > askuser.MaxFieldTitleChars || utf8.RuneCountInString(field.Description) > askuser.MaxFieldDescriptionChar {
		return field, "field_text_over_bound"
	}
	if len(property.Properties) > 0 || len(property.Types) != 0 {
		return field, "field_kind_unsupported"
	}
	var cause string
	switch property.Type {
	case "string":
		cause = stringField(&field, property)
	case "number", "integer":
		field.Kind = askuser.FieldNumber
		if property.Type == "integer" {
			field.Kind = askuser.FieldInteger
		}
		field.Minimum, field.Maximum = property.Minimum, property.Maximum
		if len(property.Default) > 0 {
			var number float64
			if json.Unmarshal(property.Default, &number) != nil {
				return field, "field_default_invalid"
			}
			field.Default = &askuser.FieldValue{Number: &number}
		}
	case "boolean":
		field.Kind = askuser.FieldBoolean
		if len(property.Default) > 0 {
			var value bool
			if json.Unmarshal(property.Default, &value) != nil {
				return field, "field_default_invalid"
			}
			field.Default = &askuser.FieldValue{Bool: &value}
		}
	case "array":
		cause = choicesField(&field, property)
	default:
		cause = "field_kind_unsupported"
	}
	return field, cause
}
