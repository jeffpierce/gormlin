import { ChildResultLabelsSchema } from './generated/childResult.gen';
import type { ChildResultLabel, ChildResultLabelsReply } from './generated/childResult.gen';
import { failure } from './clientTypes';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Waiter = { readonly resolve: (label: ChildResultLabel) => void; readonly reject: (cause: unknown) => void };

/** The host's batch bound (seam.ChildResultLabelsMax). */
export const LABEL_BATCH_MAX = 64;
/** Cards mount in one commit; this window gathers all of their label asks into one host read. */
const GATHER_MS = 8;

/**
 * Coalesces label reads asked for inside one short window into batched host
 * reads, so a transcript with many worker-result cards costs one bridge read per
 * 64 cards instead of one per card. Each asker still gets its own label, or its
 * own typed refusal when the host could not label that id.
 */
export function createChildResultLabelBatcher(request: Request): (resultId: string) => Promise<ChildResultLabel> {
  const waiters = new Map<string, Waiter[]>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = (): void => {
    timer = undefined;
    const ids = [...waiters.keys()];
    for (let at = 0; at < ids.length; at += LABEL_BATCH_MAX) {
      const slice = ids.slice(at, at + LABEL_BATCH_MAX);
      const taken = new Map(slice.map((id) => [id, waiters.get(id)!] as const));
      slice.forEach((id) => waiters.delete(id));
      void request('query', ChildResultLabelsSchema, { result_ids: slice }, [ChildResultLabelsSchema])
        .then((raw) => {
          const reply = raw as ChildResultLabelsReply;
          const answered = new Set<string>();
          for (const label of reply.labels) { answered.add(label.result_id); taken.get(label.result_id)?.forEach((w) => w.resolve(label)); }
          for (const miss of reply.unavailable) {
            answered.add(miss.result_id);
            taken.get(miss.result_id)?.forEach((w) => w.reject(failure(miss.code, ChildResultLabelsSchema, null, miss.message)));
          }
          for (const [id, list] of taken) if (!answered.has(id)) list.forEach((w) => w.reject(failure('unexpected-reply', ChildResultLabelsSchema, null, 'The host reply did not name this child result.')));
        }, (cause: unknown) => { for (const list of taken.values()) list.forEach((w) => w.reject(cause)); });
    }
  };
  return (resultId) => new Promise<ChildResultLabel>((resolve, reject) => {
    const list = waiters.get(resultId);
    if (list) list.push({ resolve, reject }); else waiters.set(resultId, [{ resolve, reject }]);
    timer ??= setTimeout(flush, GATHER_MS);
  });
}
