import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { PalaceRecallClient, PalaceRecallIntent } from '../bridge/palaceRecallClient';
import { PALACE_RECALL_MAX_QUERY_BYTES } from '../bridge/palaceConstants';
import type { PalaceRecallGate as PalaceRecallGateReason, PalaceRecallPage } from '../bridge/generated/palace.gen';
import { displayMemoryDate, displayMemoryWriter, type MemoryBankController } from './useMemoryBankController';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import { MemoryRecallAuthority } from './MemoryRecallAuthority';
import { stateFor } from '../state-vocab';
import type { StateKind } from '../state-vocab';
import './memoryRecall.css';

/*
 * MemoryRecall.tsx — the Admin › Memory › Memory Bank consumer named by
 * the recall contract (the named operator surface is Admin ›
 * Memory › Memory Bank, where a recall runs against the selected database with
 * its stage trace and its gate reason visible in existing composition and
 * tokens). It is a read control and nothing else: recall writes nothing, so
 * this panel offers no action that could.
 *
 * What it must not hide:
 *  - the gate reason, on the page and on every result, as shape+colour+word
 *    rather than colour alone (state-vocab/README Rule 2);
 *  - the Generation each result was computed from, because a recall page is
 *    only true of the snapshot it read;
 *  - the scope warning, because a rank here is comparable only inside this one
 *    call;
 *  - a degraded page, because an empty degraded recall is an incomplete index
 *    rather than proof that no relevant memory exists.
 *
 * An empty page with a rejection reason is rendered as a successful no-answer,
 * never as an error: only a transport or protocol refusal reaches the error
 * notice.
 */

const GATE_STATE: Readonly<Record<string, StateKind>> = {
  passed_exact_anchor: 'accepted',
  passed_dense_floor: 'accepted',
  passed_bm25f_floor: 'accepted',
  rejected_all_arms_weak: 'gated',
  rejected_ambiguous: 'gated',
  rejected_empty: 'empty',
};

const gateState = (reason: PalaceRecallGateReason): StateKind => GATE_STATE[reason] ?? 'no-data';
const gateWords: Readonly<Record<string, string>> = {
  passed_exact_anchor: 'matched an exact anchor',
  passed_dense_floor: 'cleared the dense floor',
  passed_bm25f_floor: 'cleared the lexical floor',
  rejected_all_arms_weak: 'every arm was below its floor',
  rejected_ambiguous: 'dense and lexical evidence disagreed',
  rejected_empty: 'no candidate reached the gate',
};
const gateExplanation = (reason: PalaceRecallGateReason): string => gateWords[reason] ?? 'no gate reason was reported';

const message = (cause: unknown, fallback: string): string =>
  cause instanceof Error && cause.message ? cause.message
    : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : fallback;

const generationStamp = (page: PalaceRecallPage): string =>
  page.generations.map((entry) => `${entry.database} #${entry.sequence} ${entry.digest.slice(0, 12)}`).join(' · ');

interface Props {
  readonly client: PalaceRecallClient;
  readonly memory: MemoryBankController;
  readonly busy: boolean;
}

export function MemoryRecall({ client, memory, busy }: Props) {
  const [text, setText] = useState('');
  const [settled, setSettled] = useState<{ readonly page: PalaceRecallPage; readonly query: string; readonly database: string; readonly archive: string; readonly intent: PalaceRecallIntent } | null>(null);
  const [intent, setIntent] = useState<PalaceRecallIntent>('current');
  const [recalling, setRecalling] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mounted = useRef(true);
  const generation = useRef(0);
  const database = useRef(memory.database);
  database.current = memory.database;
  const scope = useRef({ archive: memory.archive, intent });
  scope.current = { archive: memory.archive, intent };
  const page = settled && settled.database === memory.database && settled.archive === memory.archive && settled.intent === intent ? settled.page : null;
  const applied = page ? settled!.query : '';

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; generation.current += 1; }; }, []);
  // A recall page is true only of the database and archive filter it ran
  // under, so changing either discards it rather than leaving a stale page
  // labelled with the new selection.
  useEffect(() => { generation.current += 1; setSettled(null); setError(null); setRecalling(false); }, [memory.archive, memory.database]);

  const recall = useCallback(() => {
    const target = database.current;
    const query = text.trim();
    if (!target || !query || busy || new TextEncoder().encode(text).byteLength > PALACE_RECALL_MAX_QUERY_BYTES) return;
    const archive = memory.archive, selectedIntent = intent;
    const token = ++generation.current;
    setRecalling(true);
    setError(null);
    setSettled(null);
    void client.palaceRecallSingle({ database: target, query, archive, authority_intent: selectedIntent })
      .then((next) => { if (mounted.current && token === generation.current && database.current === target && scope.current.archive === archive && scope.current.intent === selectedIntent) setSettled({ page: next, query, database: target, archive, intent: selectedIntent }); })
      .catch((cause) => { if (mounted.current && token === generation.current && database.current === target && scope.current.archive === archive && scope.current.intent === selectedIntent) setError(message(cause, 'Recall could not be completed.')); })
      .finally(() => { if (mounted.current && token === generation.current) setRecalling(false); });
  }, [busy, client, intent, memory.archive, text]);

  const overLimit = new TextEncoder().encode(text).byteLength > PALACE_RECALL_MAX_QUERY_BYTES;

  return <section className="memoryBank__semantic" aria-labelledby="memory-recall-heading">
    <div className="memoryBank__cardHeader"><div>
      <h2 id="memory-recall-heading">Recall</h2>
      <p className="memoryBank__semanticHelp" title="Fuse the lexical, exact-anchor and dense arms for one query against the selected database. Ranks are comparable only inside one recall.">Searches the selected database for one query.</p>
    </div></div>
    <div className="memoryBank__semanticControls">
      <label>Query<input value={text} onChange={(event) => setText(event.target.value)} onKeyDown={(event) => { if (!inputMethodOwnsKey(event, 'memory_recall', 'admin') && event.key === 'Enter') recall(); }} disabled={busy} maxLength={PALACE_RECALL_MAX_QUERY_BYTES} placeholder="Describe what you are trying to recall" /></label>
      <button type="button" onClick={recall} disabled={!memory.database || !text.trim() || overLimit || busy}>{recalling ? 'Recalling…' : 'Recall'}</button>
    </div>
    <label className="memoryRecall__intent">Authority view
      <select value={intent} disabled={busy} aria-describedby="memory-recall-intent-help" onChange={(event) => {
        generation.current += 1; setSettled(null); setError(null); setRecalling(false);
        setIntent(event.target.value === 'historical' ? 'historical' : 'current');
      }}><option value="current">Current</option><option value="historical">Historical</option></select>
    </label>
    <p id="memory-recall-intent-help" className="memoryBank__semanticHelp">Historical recall includes superseded memories and their lineage. The selected archive filter still applies.</p>
    {recalling && <p className="memoryBank__semanticCoverage" role="status">Recalling memories…</p>}
    {overLimit && <p className="memoryBank__notice memoryBank__notice--error" role="alert">Query text is longer than the {PALACE_RECALL_MAX_QUERY_BYTES.toLocaleString()}-byte maximum.</p>}
    {error && <p className="memoryBank__notice memoryBank__notice--error" role="alert"><CodedMessage text={error} /></p>}
    {page && <p className="memoryBank__semanticCoverage" role="status">
      <StatusIndicator state={stateFor(gateState(page.gate_reason_code))} />
      <span> Query “{applied}” observed at {displayMemoryDate(page.observed_at)}: {page.count} {page.count === 1 ? 'result' : 'results'} by {page.search_method || 'unreported'} search — {gateExplanation(page.gate_reason_code)}.</span>
    </p>}
    {page && <p className="memoryBank__semanticCoverage">Generation {generationStamp(page) || 'unreported'} · authority intent {page.authority_intent || 'unreported'} · {page.scope_warning}</p>}
    {page?.authority_intent_warning && <p className="memoryBank__notice" role="status">{page.authority_intent_warning}</p>}
    {page?.degradation && <p className="memoryBank__notice memoryBank__notice--status" role="status">
      <StatusIndicator state={stateFor('temporarily-degraded')} />
      <span> This recall ran in {page.degradation.mode} on {page.degradation.arms.join(' and ') || 'no'} {page.degradation.arms.length === 1 ? 'arm' : 'arms'}. An empty page here means an incomplete index, not that nothing relevant exists.</span>
      <span> Embedding model {page.profile.model || 'unknown'}; configuration revision {page.profile.config_revision || 'unknown'}.</span>
    </p>}
    {page && page.results.length > 0 && <ul className="memoryBank__semanticHits">{page.results.map((item) => <li key={`${item.database}:${item.memory.id}`}>
      <button type="button" onClick={() => { if (!memory.dirty) void memory.selectMemory(item.memory.id); }} disabled={busy || memory.dirty || item.database !== memory.database}>
        <strong>{item.memory.subject || '(untitled)'}</strong>
        <span>Rank {item.rank} · score {item.score.toFixed(4)} · #{item.memory.id} · {item.database} · {displayMemoryDate(item.memory.updated_at)}</span>
        <span>Written by {displayMemoryWriter(item.memory.written_by)}</span>
        <span><StatusIndicator state={stateFor(gateState(item.gate_reason_code))} showWord={false} /> {gateExplanation(item.gate_reason_code)}{item.evidence?.bm25f_score === undefined ? '' : ` · lexical ${item.evidence.bm25f_score.toFixed(3)}`}{item.evidence?.dense_raw_cosine === undefined ? '' : ` · cosine ${item.evidence.dense_raw_cosine.toFixed(3)}`}{item.evidence?.anchor_kind ? ` · anchor ${item.evidence.anchor_kind}` : ''}</span>
      </button>
      <MemoryRecallAuthority value={item.authority_bundle} />
    </li>)}</ul>}
    {page && page.results.length === 0 && <p className="memoryBank__semanticCoverage">This recall returned no results. That is an answer, not a failure: {gateExplanation(page.gate_reason_code)}.</p>}
    {memory.dirty && page && <p className="memoryBank__notice" title="Save your draft before opening a memory from recall results.">Save your draft to open a recall result.</p>}
  </section>;
}
