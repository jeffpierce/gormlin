import { CodedMessage } from '../shell/CodedMessage';
import type { MemoryGraphMutationController } from './useMemoryGraphMutationController';

/** Visible before memory selection, so a failed relationship change can be retried. */
export function MemoryGraphRecovery({ controller: c }: {
  readonly controller: MemoryGraphMutationController;
}) {
  const pending = c.pendingMutation;
  const receipt = c.receipt;
  if (!pending && !receipt && !c.error) return null;
  return <section className="memoryGraphRecovery" aria-label="Relationship change status">
    {pending && c.busy && <p role="status">Saving the {pending.action === 'link' ? 'addition' : 'removal'} of {pending.database} #{pending.source_id} → #{pending.target_id} · {pending.relation_type}.</p>}
    {receipt && <p role="status">Saved {receipt.action === 'link' ? 'addition' : 'removal'}: {receipt.action === 'link' ? receipt.added : receipt.removed} stored {receipt.action === 'link' ? receipt.added === 1 ? 'row' : 'rows' : receipt.removed === 1 ? 'row' : 'rows'}. {receipt.database}: #{receipt.source_id} → #{receipt.target_id} · {receipt.relation_type}.</p>}
    {c.error && <p className="memoryRelationships__mutationError" role="alert"><CodedMessage text={c.error} /></p>}
    {pending && c.error && !c.busy && <button type="button" onClick={c.retry}>Retry</button>}
  </section>;
}
