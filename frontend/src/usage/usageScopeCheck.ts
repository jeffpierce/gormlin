import type { UsageSummaryReply } from '../bridge/generated/usage.gen';
import type { UsageSummaryQuery, UsageSummaryView, ValidatedContextScope } from './usageClient';

const sameInstant = (a: string, b: string) => Number.isFinite(Date.parse(a)) && Date.parse(a) === Date.parse(b);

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
  const scope: ValidatedContextScope = {
    conversation_id: payload.context_conversation_id,
    selected_binding_id: payload.selected_binding_id,
    selected_route_model: payload.selected_route_model === undefined ? undefined : { ...payload.selected_route_model },
  };
  return { ...reply, validated_context_scope: scope };
}
