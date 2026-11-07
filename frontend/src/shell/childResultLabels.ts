import { createContext, useContext, useEffect, useState } from 'react';
import type { ChildResultLabel } from '../bridge/generated/childResult.gen';
import { adminErrorText } from '../admin/adminErrorText';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/** Reads a child result's label from the host (ChildResultLabelSchema). */
export type ReadChildResultLabel = (resultId: string) => Promise<ChildResultLabel>;

/** Provided by the chat surface; without it a card names the agent by id. */
export const ChildResultLabelSource = createContext<ReadChildResultLabel | null>(null);

// Labels the host already derived this session, by result id. Bounded: the
// oldest is forgotten past LIMIT and simply read again when next shown.
const LIMIT = 256;
const labels = new Map<string, ChildResultLabel>();
const inFlight = new Map<string, Promise<ChildResultLabel>>();

export function rememberChildResultLabel(label: ChildResultLabel): void {
  labels.delete(label.result_id);
  labels.set(label.result_id, label);
  if (labels.size > LIMIT) labels.delete(labels.keys().next().value!);
}

function read(source: ReadChildResultLabel, resultId: string): Promise<ChildResultLabel> {
  const pending = inFlight.get(resultId);
  if (pending) return pending;
  const next = source(resultId).then((label) => { rememberChildResultLabel(label); return label; })
    .finally(() => inFlight.delete(resultId));
  inFlight.set(resultId, next);
  return next;
}

/** The child's title and agent name for a declared result, read on demand. A
 * failed read is reported once per mount and leaves the card on its fallback. */
export function useChildResultLabel(resultId: string | undefined): { readonly label?: ChildResultLabel; readonly error?: string } {
  const source = useContext(ChildResultLabelSource);
  const [state, setState] = useState<{ readonly label?: ChildResultLabel; readonly error?: string }>({});
  useEffect(() => {
    if (source === null || resultId === undefined || labels.has(resultId)) return;
    let live = true;
    read(source, resultId).then((label) => { if (live) setState({ label }); }, (cause: unknown) => {
      const error = adminErrorText(cause, 'The child result label could not be read.');
      if (live) setState({ error });
      reportActiveUIEvent({ level: 'warn', event: 'transcript.child_result_label_unavailable', surface: 'chat', cause: error.slice(0, 200),
        fields: { module: 'shell.transcript', result_id: resultId, effect: 'card_names_agent_by_id' } });
    });
    return () => { live = false; };
  }, [source, resultId]);
  const cached = resultId === undefined ? undefined : labels.get(resultId);
  return cached ? { label: cached } : state;
}
