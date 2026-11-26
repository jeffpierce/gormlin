import { createContext, useContext, useEffect, useState } from 'react';
import type { ChildResultLabel } from '../bridge/generated/childResult.gen';
import { adminErrorText } from '../admin/adminErrorText';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/** Reads a child result's label from the host (ChildResultLabelSchema). */
export type ReadChildResultLabel = (resultId: string) => Promise<ChildResultLabel>;

/** Provided by the chat surface; without it a card names the agent by id. */
export const ChildResultLabelSource = createContext<ReadChildResultLabel | null>(null);

// Labels the host already derived this session, by result id, and the reads
// that failed (their plain-language cause). Bounded: the oldest is forgotten
// past LIMIT and simply read again when next shown. A failure is kept so a
// card that remounts (scrolling, switching chats) does not ask the host again
// or report the same failure again; a reload asks afresh.
const LIMIT = 256;
const labels = new Map<string, ChildResultLabel>();
const failures = new Map<string, string>();
const inFlight = new Map<string, Promise<ChildResultLabel>>();

function remember<T>(map: Map<string, T>, key: string, value: T): void {
  map.delete(key);
  map.set(key, value);
  if (map.size > LIMIT) map.delete(map.keys().next().value!);
}

export function rememberChildResultLabel(label: ChildResultLabel): void {
  failures.delete(label.result_id);
  remember(labels, label.result_id, label);
}

// One read per result id at a time. A failure is cached and reported here,
// once per result id, not by each card that mounts.
function read(source: ReadChildResultLabel, resultId: string): Promise<ChildResultLabel> {
  const pending = inFlight.get(resultId);
  if (pending) return pending;
  const next = source(resultId).then((label) => { rememberChildResultLabel(label); return label; }, (cause: unknown) => {
    const error = adminErrorText(cause, 'The child result label could not be read.');
    remember(failures, resultId, error);
    reportActiveUIEvent({ level: 'warn', event: 'transcript.child_result_label_unavailable', surface: 'chat', cause: error.slice(0, 200),
      fields: { module: 'shell.transcript', result_id: resultId, effect: 'card_names_agent_by_id', retry: 'after_reload' } });
    throw cause;
  }).finally(() => inFlight.delete(resultId));
  inFlight.set(resultId, next);
  return next;
}

/** The child's title and agent name for a declared result, read on demand. A
 * failed read is reported once per result id and session, and the card stays
 * on its fallback without asking again. */
export function useChildResultLabel(resultId: string | undefined): { readonly label?: ChildResultLabel; readonly error?: string } {
  const source = useContext(ChildResultLabelSource);
  const [state, setState] = useState<{ readonly label?: ChildResultLabel; readonly error?: string }>({});
  useEffect(() => {
    if (source === null || resultId === undefined || labels.has(resultId) || failures.has(resultId)) return;
    let live = true;
    read(source, resultId).then((label) => { if (live) setState({ label }); }, (cause: unknown) => {
      if (live) setState({ error: failures.get(resultId) ?? adminErrorText(cause, 'The child result label could not be read.') });
    });
    return () => { live = false; };
  }, [source, resultId]);
  if (resultId === undefined) return state;
  const cached = labels.get(resultId);
  if (cached) return { label: cached };
  const failed = failures.get(resultId);
  return failed !== undefined ? { error: failed } : state;
}
