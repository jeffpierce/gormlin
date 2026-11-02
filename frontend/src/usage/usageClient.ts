import { SchemaUsageSummary } from '../bridge/generated/usage.gen';
import type { UsageSummaryReply, UsageSummaryRequest } from '../bridge/generated/usage.gen';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import { checkUsageScope } from './usageScopeCheck';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

/** The request scope a reply was checked against, attached for later selection joins. */
export interface ValidatedContextScope {
  readonly conversation_id?: string;
  readonly selected_binding_id?: string;
  readonly selected_route_model?: RouteModelChoice;
}

/** The host's reply plus the request scope the client checked it against. */
export type UsageSummaryView = UsageSummaryReply & { readonly validated_context_scope?: ValidatedContextScope };

/** The page's request: the route model is the page's own choice object, which Go decodes as RouteModelIntent. */
export type UsageSummaryQuery = Omit<UsageSummaryRequest, 'selected_route_model'> & { readonly selected_route_model?: RouteModelChoice };

export type UsageSummaryClient = { usageSummary(payload: UsageSummaryQuery): Promise<UsageSummaryView> };

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so their shape is not re-validated here. The
// client still refuses a reply that answers a different scope than was asked.
export function usageRequests(request: Request): UsageSummaryClient {
  return {
    async usageSummary(payload: UsageSummaryQuery): Promise<UsageSummaryView> {
      if (payload.calendar_date !== undefined && !(/^\d{4}-\d{2}-\d{2}$/.test(payload.calendar_date) || payload.calendar_date === 'today')) throw new Error('Usage calendar_date must be today or YYYY-MM-DD.');
      if (payload.calendar_timezone !== undefined && payload.calendar_timezone !== 'local' && payload.calendar_timezone !== 'UTC') throw new Error('Usage calendar_timezone must be local or UTC.');
      if ((payload.calendar_date !== undefined || payload.calendar_timezone !== undefined) && (payload.window_start !== undefined || payload.window_end !== undefined)) throw new Error('Usage calendar scope cannot be combined with explicit UTC bounds.');
      const reply = (await request('query', SchemaUsageSummary, { ...payload }, [SchemaUsageSummary], 30_000)) as UsageSummaryReply;
      return checkUsageScope(reply, payload);
    },
  };
}
