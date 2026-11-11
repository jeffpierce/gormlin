import { CodedMessage } from '../shell/CodedMessage';
import { useState } from 'react';
import type { PalaceGraphPage as GraphPage } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';
import type { MemoryGraphMutationController } from './useMemoryGraphMutationController';

interface Props {
  readonly page: GraphPage | null; readonly memory: MemoryBankController;
  readonly mutation: MemoryGraphMutationController; readonly busy: boolean; readonly loading: boolean; readonly unavailable: boolean;
  readonly queryError: string; readonly onRefresh: () => Promise<void>;
}

const positiveID = (value: string): number | null => { const id = Number(value); return Number.isSafeInteger(id) && id > 0 ? id : null; };
const creationMetadata = (bidirectional: boolean, sourceID: number, targetID: number): string => {
  if (!bidirectional) return '';
  return sourceID === targetID ? ' · created with bidirectional option (self-link stored once)' : ' · created with reverse link';
};

export function MemoryRelationshipEditor({ page, memory, mutation, busy, onRefresh }: Props) {
  const { draft, setDraft, formError, setFormError } = mutation; const [refreshError, setRefreshError] = useState(''); const [refreshing, setRefreshing] = useState(false);
  const blocked = busy || memory.dirty || mutation.busy;
  const refreshAfterEffect = async (): Promise<void> => { setRefreshing(true); setRefreshError(''); try { await onRefresh(); } catch (cause) { setRefreshError(cause instanceof Error ? cause.message : 'Relationship changed, but the graph could not be refreshed.'); } finally { setRefreshing(false); } };
  const add = async (): Promise<void> => {
    const target = positiveID(draft.targetText); const value = Number(draft.strength);
    if (target === null || !draft.relation.trim() || !draft.strength.trim() || !Number.isFinite(value) || value < 0) { setFormError('Enter a positive target ID, a relation, and a finite nonnegative strength.'); return; }
    setFormError(null); try { const receipt = await mutation.submit({ action: 'link', target_id: target, relation_type: draft.relation, strength: value, bidirectional: draft.bidirectional }); if (receipt) await refreshAfterEffect(); } catch (cause) { if (cause instanceof Error && cause.message.startsWith('Invalid Palace relationship')) setFormError(cause.message); }
  };
  const remove = async (sourceID: number, targetID: number, relationType: string): Promise<void> => {
    if (!window.confirm(`Remove all matching semantic links in ${memory.database} from #${sourceID} to #${targetID} with relation “${relationType}”?${sourceID === targetID ? '' : ' Reverse links will remain.'}`)) return;
    setFormError(null); try { const receipt = await mutation.submit({ action: 'unlink', source_id: sourceID, target_id: targetID, relation_type: relationType, bidirectional: false }); if (receipt) await refreshAfterEffect(); } catch (cause) { if (cause instanceof Error && cause.message.startsWith('Invalid Palace relationship')) setFormError(cause.message); }
  };
  const rows = page ? Array.from(new Map(page.edges.filter((edge) => edge.class === 'semantic').map((edge) => {
    const key = `${edge.source.id}:${edge.target.id}:${edge.relation_type}`; return [key, edge] as const;
  })).values()) : [];
  return <section className="memoryRelationships__editor" aria-label="Edit semantic relationships">
    <h3>Edit semantic relationships</h3>
    <p title="Add a semantic link to a memory ID, or remove matching rows shown below. Palace applies the edit to its current graph.">Add or remove semantic links by memory ID.</p>
    <div className="memoryRelationships__editForm">
      <label>Target memory ID<input inputMode="numeric" value={draft.targetText} onChange={(event) => setDraft({ targetText: event.target.value })} disabled={blocked} /></label>
      <label>Relation<input value={draft.relation} maxLength={256} onChange={(event) => setDraft({ relation: event.target.value })} disabled={blocked} /></label>
      <label>Strength<input inputMode="decimal" value={draft.strength} onChange={(event) => setDraft({ strength: event.target.value })} disabled={blocked} /></label>
      <label className="memoryRelationships__check"><input type="checkbox" checked={draft.bidirectional} onChange={(event) => setDraft({ bidirectional: event.target.checked })} disabled={blocked} /> Bidirectional</label>
      <button type="button" onClick={() => void add()} disabled={blocked}>Add relationship</button>
    </div>
    {rows.length > 0 && <div className="memoryRelationships__removals"><h4>Remove matching semantic rows</h4>{rows.map((edge) => <div className="memoryRelationships__removal" key={`${edge.source.id}:${edge.target.id}:${edge.relation_type}`}><span>#{edge.source.id} → #{edge.target.id} · {edge.relation_type}{creationMetadata(edge.bidirectional, edge.source.id, edge.target.id)}</span><button type="button" onClick={() => void remove(edge.source.id, edge.target.id, edge.relation_type)} disabled={blocked}>Remove all matching</button></div>)}</div>}
    {formError && <p className="memoryRelationships__mutationError" role="alert"><CodedMessage text={formError} /></p>}
    {refreshing && <p role="status">Refreshing relationships…</p>}{refreshError && <p className="memoryRelationships__mutationError" role="alert"><CodedMessage text={refreshError} /></p>}
  </section>;
}
