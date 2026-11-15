package onboardingkey

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type anthropicPage struct {
	Models  []seam.ProviderModel
	HasMore bool
	LastID  string
}

func decodeAnthropic(raw []byte) ([]seam.ProviderModel, error) {
	page, err := decodeAnthropicPage(raw)
	return page.Models, err
}

func decodeAnthropicPage(raw []byte) (anthropicPage, error) {
	var body struct {
		Data    []json.RawMessage `json:"data"`
		HasMore bool              `json:"has_more"`
		LastID  *string           `json:"last_id"`
	}
	if !completeJSON(raw, &body) || body.Data == nil {
		return anthropicPage{}, invalid("inventory_invalid")
	}
	page := anthropicPage{Models: make([]seam.ProviderModel, 0, len(body.Data)), HasMore: body.HasMore}
	if body.LastID != nil {
		page.LastID = *body.LastID
	}
	for _, rawModel := range body.Data {
		model, ok := decodeAnthropicModel(rawModel)
		if ok {
			page.Models = append(page.Models, model)
		}
	}
	return page, nil
}

func decodeAnthropicModel(raw json.RawMessage) (seam.ProviderModel, bool) {
	var item map[string]json.RawMessage
	if json.Unmarshal(raw, &item) != nil || item == nil {
		return seam.ProviderModel{}, false
	}
	id, ok := jsonString(item["id"])
	if !ok || !validModelID(id) {
		return seam.ProviderModel{}, false
	}
	if value, exists := item["type"]; exists && !isNull(value) {
		typeName, valid := jsonString(value)
		if !valid || typeName != "model" {
			return seam.ProviderModel{}, false
		}
	}
	name := id
	if value, exists := item["display_name"]; exists && !isNull(value) {
		if parsed, valid := jsonString(value); valid && safeOptionalText(parsed, 512) {
			name = parsed
		} else {
			optionalMetadataWarning(id, "display_name", "invalid_shape")
		}
	}
	model := seam.ProviderModel{ID: id, DisplayName: name, Methods: []string{"messages"}, RemoteModel: id, RemoteHost: "api.anthropic.com"}
	model.InputTokenLimit = optionalPositiveInt(item["max_input_tokens"], id, "max_input_tokens")
	model.OutputTokenLimit = optionalPositiveInt(item["max_tokens"], id, "max_tokens")
	if value, exists := item["line"]; exists && !isNull(value) {
		if parsed, valid := jsonString(value); valid && safeOptionalText(parsed, 128) {
			model.Line = parsed
		} else {
			optionalMetadataWarning(id, "line", "invalid_shape")
		}
	}
	if value, exists := item["lifecycle"]; exists && !isNull(value) {
		if parsed, valid := jsonString(value); valid && safeOptionalText(parsed, 128) {
			model.Lifecycle = parsed
		} else {
			optionalMetadataWarning(id, "lifecycle", "invalid_shape")
		}
	}
	if value, exists := item["created_at"]; exists && !isNull(value) {
		if parsed, valid := jsonString(value); valid && safeOptionalText(parsed, 128) {
			if created, err := time.Parse(time.RFC3339Nano, parsed); err == nil {
				model.CreatedAt = &created
			} else {
				optionalMetadataWarning(id, "created_at", "invalid_timestamp")
			}
		} else {
			optionalMetadataWarning(id, "created_at", "invalid_shape")
		}
	}
	if value, exists := item["capabilities"]; exists && !isNull(value) {
		model.Capabilities = decodeAnthropicCapabilities(value, id)
	}
	return model, true
}

func decodeAnthropicCapabilities(raw json.RawMessage, modelID string) *seam.ModelCapabilities {
	var facts map[string]json.RawMessage
	if json.Unmarshal(raw, &facts) != nil || facts == nil {
		optionalMetadataWarning(modelID, "capabilities", "invalid_shape")
		return nil
	}
	out := &seam.ModelCapabilities{}
	if value, exists := facts["effort"]; exists && !isNull(value) {
		out.Effort = decodeEffortCapability(value, modelID)
	}
	if value, exists := facts["thinking"]; exists && !isNull(value) {
		out.Thinking = decodeThinkingCapability(value, modelID)
	}
	// image_input.supported is the Models API's vision fact; composer image
	// gating reads it as input modalities. Absent or malformed stays unknown.
	if value, exists := facts["image_input"]; exists && !isNull(value) {
		if support, ok := decodeCapabilitySupport(value, modelID, "capabilities.image_input"); ok && support.Supported != nil {
			out.InputModalities = []string{"text"}
			if *support.Supported {
				out.InputModalities = append(out.InputModalities, "image")
			}
		}
	}
	if out.Effort == nil && out.Thinking == nil && out.InputModalities == nil {
		return nil
	}
	return out
}

func decodeEffortCapability(raw json.RawMessage, modelID string) *seam.ModelEffortCapability {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		optionalMetadataWarning(modelID, "capabilities.effort", "invalid_shape")
		return nil
	}
	if len(fields) > 66 {
		optionalMetadataWarning(modelID, "capabilities.effort", "too_many_fields")
		return nil
	}
	out := &seam.ModelEffortCapability{}
	out.Supported = optionalBool(fields["supported"], modelID, "capabilities.effort.supported")
	if value, exists := fields["default"]; exists && !isNull(value) {
		if parsed, ok := jsonString(value); ok && safeOptionalText(parsed, 128) {
			out.Default = parsed
		} else {
			optionalMetadataWarning(modelID, "capabilities.effort.default", "invalid_shape")
		}
	}
	// Anthropic currently publishes native effort tokens as direct keys on
	// EffortCapability. Accept a levels object too so future compatible shape
	// changes remain open, while preserving the provider's exact token strings.
	levels := make(map[string]seam.ModelCapabilitySupport)
	for name, value := range fields {
		if name == "supported" || name == "default" || name == "levels" {
			continue
		}
		if !safeOptionalText(name, 128) || name == "" {
			optionalMetadataWarning(modelID, "capabilities.effort", "invalid_key")
			continue
		}
		if support, ok := decodeCapabilitySupport(value, modelID, "capabilities.effort."+name); ok {
			levels[name] = support
		}
	}
	if value, exists := fields["levels"]; exists && !isNull(value) {
		for name, support := range decodeCapabilityMap(value, modelID, "capabilities.effort.levels") {
			levels[name] = support
		}
	}
	if len(levels) > 0 {
		out.Levels = levels
	}
	return out
}

func decodeThinkingCapability(raw json.RawMessage, modelID string) *seam.ModelThinkingCapability {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) > 64 {
		optionalMetadataWarning(modelID, "capabilities.thinking", "invalid_shape")
		return nil
	}
	out := &seam.ModelThinkingCapability{}
	out.Supported = optionalBool(fields["supported"], modelID, "capabilities.thinking.supported")
	if value, exists := fields["types"]; exists && !isNull(value) {
		out.Types = decodeCapabilityMap(value, modelID, "capabilities.thinking.types")
	}
	return out
}

func decodeCapabilityMap(raw json.RawMessage, modelID, field string) map[string]seam.ModelCapabilitySupport {
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil || values == nil || len(values) > 64 {
		optionalMetadataWarning(modelID, field, "invalid_shape")
		return nil
	}
	out := make(map[string]seam.ModelCapabilitySupport, len(values))
	for name, value := range values {
		if !safeOptionalText(name, 128) || len(name) == 0 {
			optionalMetadataWarning(modelID, field, "invalid_key")
			continue
		}
		if support, ok := decodeCapabilitySupport(value, modelID, field+"."+name); ok {
			out[name] = support
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func decodeCapabilitySupport(raw json.RawMessage, modelID, field string) (seam.ModelCapabilitySupport, bool) {
	var fact map[string]json.RawMessage
	if json.Unmarshal(raw, &fact) != nil || fact == nil || len(fact) > 8 {
		optionalMetadataWarning(modelID, field, "invalid_entry")
		return seam.ModelCapabilitySupport{}, false
	}
	return seam.ModelCapabilitySupport{Supported: optionalBool(fact["supported"], modelID, field+".supported")}, true
}

func optionalPositiveInt(raw json.RawMessage, modelID, field string) *int64 {
	if len(raw) == 0 || isNull(raw) {
		return nil
	}
	var value int64
	if json.Unmarshal(raw, &value) != nil || value < 0 || value > 100_000_000 {
		optionalMetadataWarning(modelID, field, "invalid_value")
		return nil
	}
	return &value
}

func optionalBool(raw json.RawMessage, modelID, field string) *bool {
	if len(raw) == 0 || isNull(raw) {
		return nil
	}
	var value bool
	if json.Unmarshal(raw, &value) != nil {
		optionalMetadataWarning(modelID, field, "invalid_shape")
		return nil
	}
	return &value
}

func optionalMetadataWarning(modelID, field, cause string) {
	slog.Debug("provider model optional metadata ignored", "provider", "anthropic", "model_id", modelID, "field", field, "cause", cause)
}

func jsonString(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || isNull(raw) || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func isNull(raw json.RawMessage) bool { return strings.TrimSpace(string(raw)) == "null" }

func completeJSON(raw []byte, value any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	return decoder.Decode(value) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func validModelID(value string) bool {
	return value != "" && safeOptionalText(value, 512) && strings.TrimSpace(value) == value && !strings.Contains(value, "\\")
}

func safeOptionalText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

func hasMethod(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
