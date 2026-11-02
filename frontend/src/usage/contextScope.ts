import { sameRouteModelSelection } from '../bridge/routeModelChoiceClient';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import type { UsageSummaryView } from './usageClient';

/** Join validated request provenance to the current UI selection. */
export function contextMatchesCurrentSelection(
  reply: UsageSummaryView | null,
  conversationId: string | undefined,
  selectedBindingId: string | undefined,
  selectedRouteModel: RouteModelChoice | undefined,
): boolean {
  const measurement = reply?.context_window;
  if ((measurement?.status !== 'observed' && measurement?.status !== 'estimated') || !contextRequestMatchesSelection(reply, conversationId, selectedBindingId, selectedRouteModel)) return false;
  if (measurement.status === 'estimated') return selectedRouteModel !== undefined && measurement.model_id === selectedRouteModel.vendor_model_id;
  return selectedRouteModel !== undefined ? measurement.model_id === selectedRouteModel.vendor_model_id
    : measurement.selected_binding_id === selectedBindingId;
}

/** Validated request scope also qualifies a host-confirmed empty conversation. */
export function contextRequestMatchesSelection(
  reply: UsageSummaryView | null, conversationId: string | undefined,
  selectedBindingId: string | undefined, selectedRouteModel: RouteModelChoice | undefined,
): boolean {
  const scope = reply?.validated_context_scope;
  if (!conversationId || scope?.conversation_id !== conversationId || reply?.context_window.conversation_id !== conversationId) return false;
  if (selectedRouteModel !== undefined) {
    return scope.selected_route_model !== undefined
      && sameRouteModelSelection(scope.selected_route_model, selectedRouteModel);
  }
  return scope.selected_route_model === undefined && scope.selected_binding_id === selectedBindingId;
}
