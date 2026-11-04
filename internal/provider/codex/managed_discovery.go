package codex

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ProviderModelDiscoverer = (*ManagedAdapter)(nil)

// DiscoverModels lists through the account's managed home and broker. It does
// not spawn a separate executable or consult ambient Codex profile state.
func (a *ManagedAdapter) DiscoverModels(ctx context.Context, handle seam.CredentialHandle) (seam.ProviderModelList, error) {
	if a == nil || ctx == nil {
		return seam.ProviderModelList{}, managedFailure("model_discovery_context_invalid")
	}
	request, ok := handle.(seam.CodexProtocolCredential)
	configured, configuredOK := a.admission.Binding.Credential.(seam.CodexProtocolCredential)
	if !ok || !configuredOK || !managedCredentialMatchesRequest(request, a.admission.Binding, a.affinity) {
		return seam.ProviderModelList{}, managedFailure("model_discovery_credential_mismatch")
	}
	if request.ReferenceID() != configured.ReferenceID() || request.Generation() != configured.Generation() ||
		request.SourceIdentity() != configured.SourceIdentity() {
		return seam.ProviderModelList{}, managedFailure("model_discovery_credential_mismatch")
	}
	op := seam.NewOpaqueID()
	trace := seam.NewOpaqueID()
	participant, err := a.broker.Acquire(ctx, managedbroker.Spec{
		Home: a.home, Admission: a.admission, Binding: a.binding,
		OperationID: string(op), TraceID: string(trace), Kind: managedhome.PurposeModelDiscovery,
	})
	if err != nil {
		return seam.ProviderModelList{}, err
	}
	defer participant.Close()
	result, err := appserver.ListModels(ctx, participant, appserver.ModelListOptions{IncludeHidden: false})
	if err != nil {
		return seam.ProviderModelList{}, fmt.Errorf("codex model discovery failed: %w", err)
	}
	rows := make([]seam.ProviderModel, 0, len(result.Models))
	seen := make(map[string]bool, len(result.Models))
	defaults := make(map[string]bool, len(result.Models))
	for _, model := range result.Models {
		if model.Hidden {
			continue
		}
		id := strings.TrimSpace(model.Model)
		if id == "" {
			id = strings.TrimSpace(model.ID)
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		defaults[id] = model.IsDefault
		rows = append(rows, seam.ProviderModel{ID: id, DisplayName: strings.TrimSpace(model.DisplayName),
			Capabilities: codexModelCapabilities(model)})
	}
	if len(rows) > 1 {
		sort.SliceStable(rows, func(i, j int) bool { return defaults[rows[i].ID] && !defaults[rows[j].ID] })
	}
	if len(rows) > seam.ProviderModelLimit {
		return seam.ProviderModelList{}, managedFailure("model_discovery_inventory_invalid")
	}
	attachModelWindows(a.log, a.home.Path(), string(op), rows)
	return seam.ProviderModelList{Models: rows}, nil
}

// attachModelWindows publishes each model's effective context window so the
// meter can estimate occupancy right after a switch into Codex.
func attachModelWindows(log *slog.Logger, home, operationID string, rows []seam.ProviderModel) {
	windows, cause := readModelWindows(home)
	attached := 0
	for i := range rows {
		if window, ok := windows[rows[i].ID]; ok {
			tokens := window.tokens
			rows[i].InputTokenLimit = &tokens
			attached++
		}
	}
	if log == nil {
		return
	}
	attrs := []any{"module", "provider.codex.managed", "operation_id", operationID,
		"models", len(rows), "windows_attached", attached, "source", "codex_models_cache", "cause_type", firstNonEmptyNativeID(cause, "none")}
	if attached == 0 && len(rows) > 0 {
		// The meter stays "ctx unknown" after a switch into Codex until a turn
		// reports its window: a degradation, so it warns with the cause.
		log.Warn("codex: model context windows unavailable", append(attrs, "effect", "context meter shows unknown until a turn reports its window")...)
		return
	}
	log.Info("codex: model context windows observed", attrs...)
}

func codexModelCapabilities(model appserver.Model) *seam.ModelCapabilities {
	effort := &seam.ModelEffortCapability{}
	for _, option := range model.SupportedReasoningEfforts {
		if !seam.ValidReasoningEffort(option.ReasoningEffort) {
			continue
		}
		supported := true
		if effort.Levels == nil {
			effort.Levels = make(map[string]seam.ModelCapabilitySupport)
		}
		effort.Levels[option.ReasoningEffort] = seam.ModelCapabilitySupport{Supported: &supported}
	}
	if seam.ValidReasoningEffort(model.DefaultReasoningEffort) {
		effort.Default = model.DefaultReasoningEffort
	}
	if effort.Levels == nil && effort.Default == "" {
		return nil
	}
	return &seam.ModelCapabilities{Effort: effort}
}
