import type { UsageSummaryReply } from '../bridge/generated/usage.gen';
import type { UsageSummaryQuery, UsageSummaryView, ValidatedContextScope } from './usageClient';
import { measuredModelFor } from './contextScope';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const sameInstant = (a: string, b: string) => Number.isFinite(Date.parse(a)) && Date.parse(a) === Date.parse(b);
const noteProvenanceMismatch = (payload: UsageSummaryQuery, context: UsageSummaryReply['context_window'], mismatch: string): void => {
  reportActiveUIEvent({ level: 'warn', event: 'usage.context.provenance_mismatch', surface: 'chat',
    ...(payload.context_conversation_id ?? context.conversation_id ? { conversation_id: payload.context_conversation_id ?? context.conversation_id } : {}),
    cause: mismatch, fields: { measurement_source: context.measurement_source ?? 'unspecified', reason: context.reason } });
};

/** Throws when the reply answers a different scope than the request asked for. */
export function checkUsageScope(reply: UsageSummaryReply, payload: UsageSummaryQuery): UsageSummaryView {
  if (reply.error) return reply;
  const context = reply.context_window;
  if (payload.calendar_timezone !== undefined && reply.calendar_timezone !== payload.calendar_timezone) throw new Error('Usage reply calendar timezone does not match the requested calendar scope.');
  if (payload.calendar_date !== undefined && payload.calendar_date !== 'today' && reply.calendar_date !== payload.calendar_date) throw new Error('Usage reply calendar date does not match the requested calendar scope.');
  if (payload.calendar_date === 'today' && !/^\d{4}-\d{2}-\d{2}$/.test(reply.calendar_date)) throw new Error('Usage reply today scope did not resolve to a calendar date.');
  if (payload.window_start !== undefined && !sameInstant(reply.window_start, payload.window_start)) throw new Error('Usage reply window_start does not match the requested UTC window.');
  if (payload.window_end !== undefined && !sameInstant(reply.window_end, payload.window_end)) throw new Error('Usage reply window_end does not match the requested UTC window.');
  // Evidence pages are fresh captures, not retained revisions. The host's
  // keyset cursor binds the filter/window; validate those coordinates below.
  const filter = payload.filter as Readonly<Record<string, string | undefined>>;
  const replyFilter = reply.filter as Readonly<Record<string, string | undefined>>;
  for (const key of ['account_id', 'route_instance_id', 'model_binding_id', 'billing_lane_id', 'conversation_id']) {
    if ((replyFilter[key] ?? '') !== (filter[key] ?? '')) throw new Error(`Usage reply filter does not match ${key}.`);
  }
  if (payload.selected_binding_id !== undefined && reply.live.selected_binding?.model_binding_id !== payload.selected_binding_id) throw new Error('Usage reply selected binding does not match the requested binding.');
  if (payload.context_conversation_id !== undefined && context.conversation_id !== payload.context_conversation_id) throw new Error('Usage reply context conversation does not match the request.');
  // A pool or Auto reading is measured against the member the host's window rule picked (window_scope);
  // a binding selection's estimate is Gormlin's next-request estimate and names no route model.
  const expectedModel = measuredModelFor(context, payload.selected_route_model);
  const bindingEstimate = !payload.selected_route_model && context.measurement_source === 'next_request_estimate';
  if (context.status === 'estimated' && !bindingEstimate && (expectedModel === undefined || (context.model_id ?? '') !== expectedModel)) noteProvenanceMismatch(payload, context, 'estimated_model_mismatch');
  if (context.status === 'observed' && payload.selected_route_model && (expectedModel === undefined || (context.model_id ?? '') !== expectedModel)) noteProvenanceMismatch(payload, context, 'observed_model_mismatch');
  if (context.status === 'observed' && payload.selected_route_model) {
    if (context.measurement_source === 'native_provider') {
      if (!context.provider_observation_id || !context.provider_session_id || !context.provider_turn_id
        || !context.reason.startsWith('last_native_turn')) noteProvenanceMismatch(payload, context, 'native_provider_turn_provenance_missing');
    } else {
      // The host qualifies logical selection; receipt IDs locate retained or refreshed window evidence.
      // Only an inventory window has an inventory receipt: documented, configured and default
      // windows name their source instead.
      // A reading with no window at all (no admissible pool member) has no window receipt to name.
      const inventoryWindow = context.window_tokens !== null && context.window_tokens !== undefined
        && (context.window_source === undefined || context.window_source === 'route_inventory');
      if (inventoryWindow && !context.observation_id) noteProvenanceMismatch(payload, context, 'inventory_provenance_missing');
      if (context.reason === 'last_provider_request_retained_window' && !context.window_attempt_id) noteProvenanceMismatch(payload, context, 'retained_window_attempt_missing');
    }
  }
  if (context.status === 'observed' && !payload.selected_route_model && context.selected_binding_id !== payload.selected_binding_id) noteProvenanceMismatch(payload, context, 'binding_provenance_mismatch');
  const scope: ValidatedContextScope = {
    conversation_id: payload.context_conversation_id,
    selected_binding_id: payload.selected_binding_id,
    selected_route_model: payload.selected_route_model === undefined ? undefined : { ...payload.selected_route_model },
  };
  return { ...reply, validated_context_scope: scope };
}
