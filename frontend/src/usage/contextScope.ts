import { sameRouteModelSelection } from '../bridge/routeModelChoiceClient';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';
import type { UsageSummaryView } from './usageClient';

/** The model whose reading answers the selection: the chosen model, or for a pool or Auto the member the
 * host's window rule picked (window_scope; none when no member is admissible). Undefined: wrong pool. */
export function measuredModelFor(measurement: ContextWindowMeasurement | undefined,
  selectedRouteModel: RouteModelChoice | undefined): string | undefined {
  if (!selectedRouteModel) return undefined;
  if (!selectedRouteModel.pool_id) return selectedRouteModel.vendor_model_id;
  const scope = measurement?.window_scope;
  return scope && scope.pool_id === selectedRouteModel.pool_id ? scope.model_id ?? '' : undefined;
}

/** Join validated request provenance to the current UI selection. */
export function contextMatchesCurrentSelection(
  reply: UsageSummaryView | null,
  conversationId: string | undefined,
  selectedRouteModel: RouteModelChoice | undefined,
): boolean {
  const measurement = reply?.context_window;
  if ((measurement?.status !== 'observed' && measurement?.status !== 'estimated') || !contextRequestMatchesSelection(reply, conversationId, selectedRouteModel)) return false;
  const expected = measuredModelFor(measurement, selectedRouteModel);
  if (measurement.status === 'estimated') {
    if (!selectedRouteModel) return measurement.measurement_source === 'next_request_estimate';
    return expected !== undefined && (measurement.model_id ?? '') === expected;
  }
  return selectedRouteModel !== undefined ? expected !== undefined && (measurement.model_id ?? '') === expected
    : measurement.selected_binding_id === undefined;
}

/** Validated request scope also qualifies a host-confirmed empty conversation. */
export function contextRequestMatchesSelection(
  reply: UsageSummaryView | null, conversationId: string | undefined,
  selectedRouteModel: RouteModelChoice | undefined,
): boolean {
  const scope = reply?.validated_context_scope;
  if (!conversationId || scope?.conversation_id !== conversationId || reply?.context_window.conversation_id !== conversationId) return false;
  if (selectedRouteModel !== undefined) {
    return scope.selected_route_model !== undefined
      && sameRouteModelSelection(scope.selected_route_model, selectedRouteModel);
  }
  return scope.selected_route_model === undefined && scope.selected_binding_id === undefined;
}
