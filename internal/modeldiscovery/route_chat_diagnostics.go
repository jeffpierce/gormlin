package modeldiscovery

import (
	"context"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const notChatListLimit = 2048

// countNotChat counts the listed models the listing marked unable to chat
// (seam.ProviderModel.ChatUnsupported); chat pickers leave those rows out.
func countNotChat(models []seam.ProviderModel) int {
	count := 0
	for _, model := range models {
		if model.ChatUnsupported() {
			count++
		}
	}
	return count
}

// logNotChatModels explains, once per successful route observation, which
// listed models the chat pickers (composer, DAG/heartbeat, onboarding,
// provider_models route_model_choices) leave out and the listing's reason.
// The rows stay in the inventory; Admin › Providers shows each with its
// reason. A route whose every listed model cannot chat is a degraded route
// and warns without debug. The per-model list is built only while the
// modeldiscovery debug module is selected.
func (a *Authority) logNotChatModels(ctx context.Context, o RouteObservation, notChat int) {
	if notChat == 0 {
		return
	}
	if notChat == len(o.Models) {
		a.log.Warn("route lists no chat-capable models", "effect", "the model pickers offer nothing for this route", "module", string(seam.ModuleModelDiscovery),
			"observation_id", o.ID, "account_id", o.Route.AccountID, "route_instance_id", o.Route.RouteInstanceID,
			"provider_request_id", o.ProviderRequestID, "listed", len(o.Models), "cause", "no_chat_models")
	}
	if !a.debugSelected(ctx) {
		return
	}
	var list strings.Builder
	omitted := 0
	for _, model := range o.Models {
		if !model.ChatUnsupported() {
			continue
		}
		entry := model.ID + "=" + model.UnavailableReason
		if list.Len()+len(entry)+1 > notChatListLimit {
			omitted++
			continue
		}
		if list.Len() > 0 {
			list.WriteByte(',')
		}
		list.WriteString(entry)
	}
	a.log.DebugContext(ctx, "provider models left out of chat pickers", "module", string(seam.ModuleModelDiscovery),
		"observation_id", o.ID, "account_id", o.Route.AccountID, "route_instance_id", o.Route.RouteInstanceID,
		"provider_request_id", o.ProviderRequestID, "listed", len(o.Models), "chat_candidates", len(o.Models)-notChat,
		"not_chat", notChat, "not_chat_models", list.String(), "not_chat_omitted", omitted)
}

// debugSelected reads the live debug selection for this module. The product's
// diag handler admits every level in Enabled and filters in Handle, so only its
// ModuleEnabled answers whether the debug line would be kept.
func (a *Authority) debugSelected(ctx context.Context) bool {
	if filter, ok := a.log.Handler().(interface{ ModuleEnabled(string, slog.Level) bool }); ok {
		return filter.ModuleEnabled(string(seam.ModuleModelDiscovery), slog.LevelDebug)
	}
	return a.log.Enabled(ctx, slog.LevelDebug)
}
