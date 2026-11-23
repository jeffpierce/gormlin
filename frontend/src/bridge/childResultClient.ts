import { ChildResultCaptureRefusalSchema, ChildResultNavigationSchema, ChildResultObservationSchema } from './generated/childResult.gen';
import type { ChildResultCaptureRefusalPage, ChildResultLabel, ChildResultNavigation, ChildResultObservation } from './generated/childResult.gen';

import { createChildResultLabelBatcher } from './childResultLabelBatch';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface ChildResultNavigationRequest {
  readonly result_id: string;
  readonly parent_conversation_id: string;
  readonly parent_message_id: string;
}

export interface ChildResultClient {
  /** `includeRun` asks for the child's whole run in `response`, read from its transcript; without it a result whose run is kept there carries its final segment only. */
  readonly readChildResultObservation: (resultId: string, includeRun?: boolean) => Promise<ChildResultObservation>;
  readonly readChildResultNavigation: (request: ChildResultNavigationRequest) => Promise<ChildResultNavigation>;
  readonly readChildResultCaptureRefusals: (parentConversationId: string, afterSequence?: number, limit?: number, cursorEpoch?: string) => Promise<ChildResultCaptureRefusalPage & { readonly cursor_epoch: string }>;
  readonly readChildResultLabel: (resultId: string) => Promise<ChildResultLabel>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer; the host validates every request field (see route_child_result.go).
export function childResultRequests(request: Request): ChildResultClient {
  const readLabel = createChildResultLabelBatcher(request);
  return {
    readChildResultObservation: async (resultId, includeRun = false) =>
      await request('query', ChildResultObservationSchema, { result_id: resultId, ...(includeRun ? { include_run: true } : {}) }, [ChildResultObservationSchema]) as ChildResultObservation,
    readChildResultNavigation: async (payload) =>
      await request('query', ChildResultNavigationSchema, { result_id: payload.result_id, parent_conversation_id: payload.parent_conversation_id, parent_message_id: payload.parent_message_id }, [ChildResultNavigationSchema]) as ChildResultNavigation,
    readChildResultCaptureRefusals: async (parentConversationId, afterSequence = 0, limit = 100, cursorEpoch = '') =>
      await request('query', ChildResultCaptureRefusalSchema, { parent_conversation_id: parentConversationId, after_sequence: afterSequence, limit, ...(cursorEpoch ? { cursor_epoch: cursorEpoch } : {}) }, [ChildResultCaptureRefusalSchema]) as ChildResultCaptureRefusalPage & { readonly cursor_epoch: string },
    readChildResultLabel: readLabel,
  };
}
