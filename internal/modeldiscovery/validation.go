package modeldiscovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func boundedText(v string, limit int, required bool) bool {
	if len(v) > limit || !utf8.ValidString(v) || (required && strings.TrimSpace(v) == "") {
		return false
	}
	return strings.IndexFunc(v, unicode.IsControl) < 0
}

func validBinding(b seam.BindingCoordinate) bool {
	return boundedText(string(b.ModelBindingID), 256, true) &&
		boundedText(string(b.AccountID), 256, true) && boundedText(string(b.RouteInstanceID), 256, true) &&
		boundedText(string(b.RouteTypeID), 256, true) && boundedText(b.VendorModelID, 256, true) &&
		b.ExecutionMode.Valid() && b.RouteGeneration > 0
}

// All-page completeness belongs to ProviderModelDiscoverer: its shared result
// has no cursor. A malformed model is skipped and logged with its id and cause
// so one odd vendor record does not hide every other model on the account; the
// list-level bounds still reject the whole payload.
func validateModels(list seam.ProviderModelList) ([]byte, error) {
	bad := &Error{Cause: "invalid_inventory"}
	if len(list.Models) > seam.ProviderModelLimit || !boundedText(list.ProviderRequestID, 512, false) {
		return nil, bad
	}
	ids := make(map[string]struct{}, len(list.Models))
	models := make([]seam.ProviderModel, 0, len(list.Models))
	for _, source := range list.Models {
		m := source
		m.Capabilities = seam.CloneModelCapabilities(source.Capabilities)
		if source.Methods != nil {
			m.Methods = append([]string(nil), source.Methods...)
		}
		sanitizeOptionalModelFacts(&m)
		if cause := modelProblem(m, ids); cause != "" {
			slog.Warn("provider model skipped", "effect", "the model is left out of the list the pickers offer", "module", "model-discovery", "model_id", m.ID, "cause", cause)
			continue
		}
		ids[m.ID] = struct{}{}
		models = append(models, m)
	}
	list.Models = models
	// Bound the entire shared provider payload, including request metadata.
	payload, err := json.Marshal(list)
	if err != nil || len(payload) > MaxPayloadBytes {
		return nil, bad
	}
	return json.Marshal(list.Models)
}

// modelProblem names why one model record cannot be listed, or "" when it can.
func modelProblem(m seam.ProviderModel, seen map[string]struct{}) string {
	if !boundedText(m.ID, 256, true) {
		return "invalid_id"
	}
	if _, exists := seen[m.ID]; exists {
		return "duplicate_id"
	}
	if !boundedText(m.DisplayName, 512, false) || !boundedText(m.Digest, 512, false) || !boundedText(m.RemoteModel, 256, false) ||
		!boundedText(m.RemoteHost, 2048, false) || !boundedText(m.UnavailableReason, 2048, false) {
		return "invalid_text"
	}
	if len(m.Methods) > 32 {
		return "too_many_methods"
	}
	methods := make(map[string]struct{}, len(m.Methods))
	for _, method := range m.Methods {
		if !boundedText(method, 128, true) {
			return "invalid_method"
		}
		if _, exists := methods[method]; exists {
			return "duplicate_method"
		}
		methods[method] = struct{}{}
	}
	if m.InputTokenLimit != nil && *m.InputTokenLimit < 0 || m.OutputTokenLimit != nil && *m.OutputTokenLimit < 0 {
		return "negative_token_limit"
	}
	return ""
}

func sanitizeOptionalModelFacts(model *seam.ProviderModel) {
	if !boundedText(model.DisplayName, 512, false) {
		optionalFactWarning(model.ID, "display_name")
		model.DisplayName = model.ID
	}
	if !boundedText(model.Line, 128, false) {
		optionalFactWarning(model.ID, "line")
		model.Line = ""
	}
	if !boundedText(model.Lifecycle, 128, false) {
		optionalFactWarning(model.ID, "lifecycle")
		model.Lifecycle = ""
	}
	if model.Capabilities == nil {
		return
	}
	if effort := model.Capabilities.Effort; effort != nil {
		if !boundedText(effort.Default, 128, false) {
			optionalFactWarning(model.ID, "effort.default")
			effort.Default = ""
		}
		effort.Levels = sanitizeCapabilityMap(model.ID, "effort.levels", effort.Levels)
	}
	if thinking := model.Capabilities.Thinking; thinking != nil {
		thinking.Types = sanitizeCapabilityMap(model.ID, "thinking.types", thinking.Types)
	}
}

func sanitizeCapabilityMap(modelID, field string, values map[string]seam.ModelCapabilitySupport) map[string]seam.ModelCapabilitySupport {
	if len(values) > 64 {
		optionalFactWarning(modelID, field)
		return nil
	}
	for key := range values {
		if !boundedText(key, 128, true) {
			delete(values, key)
			optionalFactWarning(modelID, field)
		}
	}
	return values
}

func optionalFactWarning(modelID, field string) {
	slog.Debug("provider model optional metadata ignored", "module", "model-discovery", "model_id", modelID,
		"field", field, "cause", "invalid_shape")
}

func scopeKey(o Observation) string {
	// Model binding/model selection are intentionally absent: bindings using the
	// same exact activated route and captured credential share one inventory.
	fields := []any{o.Binding.RouteInstanceID, o.Binding.AccountID, o.Binding.RouteTypeID,
		o.Binding.RouteGeneration, o.CredentialReference, o.CredentialGeneration}
	encoded, _ := json.Marshal(fields)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
