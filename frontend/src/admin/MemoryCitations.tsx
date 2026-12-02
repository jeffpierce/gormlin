import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { PalaceCitationClient } from '../bridge/palaceCitationClient';
import type { PalaceCitationsReply } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';
import './memoryRelationships.css';
import './memoryCitations.css';

interface Props {
  readonly client: PalaceCitationClient;
  readonly memory: MemoryBankController;
  readonly busy: boolean;
}

type Snapshot = { readonly key: string; readonly reply: PalaceCitationsReply };
type Result = { readonly snapshot: Snapshot | null; readonly error: string; readonly loading: boolean };
const empty = (): Result => ({ snapshot: null, error: '', loading: false });
const message = (cause: unknown): string => cause instanceof Error ? cause.message :
  typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The citation query could not be completed.';
const sameScope = (a: readonly string[], b: readonly string[]): boolean => {
  const sorted = [...b].sort();
  return a.length === b.length && [...a].sort().every((name, index) => name === sorted[index]);
};
const scopeText = (scope: readonly string[]): string => scope.join(', ');
const provenance = (reply: PalaceCitationsReply): string =>
  `${reply.freshness}; ${reply.generations.map((value) => `${value.database} sequence ${value.sequence}, digest ${value.digest}`).join('; ')}`;

// The parent keys this component by database and memory. A request epoch also
// fences changes to scope, archive choice, and the last saved memory revision.
export function MemoryCitations({ client, memory, busy }: Props) {
  const heading = useId();
  const [open, setOpen] = useState(false);
  const [additional, setAdditional] = useState<readonly string[]>([]);
  const [includeArchived, setIncludeArchived] = useState(false);
  const [backlinks, setBacklinks] = useState<Result>(empty);
  const [drift, setDrift] = useState<Result>(empty);
  const epoch = useRef(0);
  const mounted = useRef(true);
  const scope = [memory.database, ...additional.filter((name) => name !== memory.database)].sort();
  const scopeKey = JSON.stringify(scope);
  const key = JSON.stringify([memory.database, memory.selectedID, scopeKey, includeArchived, memory.draft.updated_at, memory.savedStatus]);
  const currentKey = useRef(key);
  currentKey.current = key;

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; epoch.current++; }; }, []);
  const load = useCallback(async () => {
    if (!open || memory.selectedID === null || !memory.database || memory.dirty) return;
    const requestEpoch = ++epoch.current;
    const requestKey = key;
    const databases: string[] = JSON.parse(scopeKey);
    setBacklinks((prior) => ({ ...prior, error: '', loading: true }));
    setDrift((prior) => ({ ...prior, error: '', loading: true }));
    const common = { databases, include_archived: includeArchived };
    const current = () => mounted.current && requestEpoch === epoch.current && currentKey.current === requestKey;
    const receive = async (action: 'backlinks' | 'drift', promise: Promise<PalaceCitationsReply>, set: (fn: (prior: Result) => Result) => void) => {
      try {
        const reply = await promise;
        if (!current()) return;
        const total = reply.visible_total ?? 0;
        const rows = reply.backlinks ?? [];
        if (reply.action !== action || !Array.isArray(reply.scope) || !sameScope(reply.scope, databases) || !reply.freshness ||
            !Array.isArray(reply.generations) || !sameScope(reply.generations.map((value) => value.database), databases) ||
            (action === 'drift' && (!Array.isArray(reply.drift) || reply.drift.some((item) => !Array.isArray(item.missing) || !Array.isArray(item.extra)))) ||
            (action === 'backlinks' && (!Array.isArray(rows) || !Number.isInteger(total) || total < rows.length || (total > 0 && !Array.isArray(reply.backlinks))))) {
          throw new Error('The host returned an unqualified citation result. Try refreshing.');
        }
        set(() => ({ snapshot: { key: requestKey, reply }, error: '', loading: false }));
      } catch (cause) {
        if (current()) set((prior) => ({ ...prior, loading: false, error: message(cause) }));
      }
    };
    await Promise.all([
      receive('backlinks', client.palaceCitations({ ...common, action: 'backlinks', database: memory.database, memory_id: memory.selectedID, limit: 100 }), setBacklinks),
      receive('drift', client.palaceCitations({ ...common, action: 'drift' }), setDrift),
    ]);
  }, [client, includeArchived, key, memory.database, memory.dirty, memory.selectedID, open, scopeKey]);

  useEffect(() => {
    if (open && !memory.dirty) void load();
    else {
      setBacklinks((prior) => ({ ...prior, loading: false }));
      setDrift((prior) => ({ ...prior, loading: false }));
    }
    return () => { epoch.current++; };
  }, [load, memory.dirty, open]);

  const toggleDatabase = (name: string, selected: boolean) => {
    epoch.current++;
    setAdditional((current) => selected ? [...current, name] : current.filter((value) => value !== name));
  };
  const stale = (result: Result) => !!result.snapshot && (result.snapshot.key !== key || !!result.error || memory.dirty);
  const backlinkReply = backlinks.snapshot?.reply;
  const backlinkRows = backlinkReply?.backlinks ?? [];
  const total = backlinkReply?.visible_total ?? 0;
  const controlsDisabled = busy || backlinks.loading || drift.loading;
  const available = new Set(memory.databases.map((item) => item.name));
  const options = [...new Set([...available, ...additional])].filter((name) => name !== memory.database).sort();

  return <section className="memoryRelationships memoryCitations" aria-labelledby={heading}>
    <button id={heading} type="button" className="memoryRelationships__toggle" aria-expanded={open} disabled={busy}
      onClick={() => setOpen((value) => !value)}><span aria-hidden="true">{open ? '−' : '+'}</span> Citations</button>
    {open && <div className="memoryRelationships__body">
      <p>Backlinks to {memory.database} #{memory.selectedID} and citation drift are read only. Results cover only the selected databases.</p>
      <fieldset className="memoryCitations__scope" disabled={busy}>
        <legend>Databases to read (up to 16)</legend>
        <label><input type="checkbox" checked disabled /> {memory.database} (selected memory)</label>
        {options.map((name) => {
          const selected = additional.includes(name);
          return <label key={name}><input type="checkbox" checked={selected} disabled={!selected && scope.length >= 16}
            onChange={(event) => toggleDatabase(name, event.target.checked)} /> {name}{!available.has(name) ? ' (no longer listed; uncheck to remove)' : ''}</label>;
        })}
      </fieldset>
      <label className="memoryCitations__archive"><input type="checkbox" checked={includeArchived} disabled={busy}
        onChange={(event) => { epoch.current++; setIncludeArchived(event.target.checked); }} /> Include archived citing memories</label>
      <div className="memoryRelationships__controls"><button type="button" onClick={() => void load()}
        disabled={controlsDisabled || memory.dirty}>Refresh citations</button></div>
      {memory.dirty && <p>Save or discard your draft to refresh citations. Earlier results describe the saved memory.</p>}
      <section aria-label="Citation backlinks">
        <h3>Backlinks</h3>
        {backlinks.loading && <p role="status">Reading backlinks.</p>}
        {backlinks.error && <p role="alert">Backlinks unavailable. {backlinks.error} {backlinks.snapshot ? 'Showing the earlier result below.' : 'Refresh to try again.'}</p>}
        {backlinkReply && <>
          <p>{stale(backlinks) ? 'Earlier result — refresh for the current selection. ' : ''}Scope: {scopeText(backlinkReply.scope)}. {total} {total === 1 ? 'backlink' : 'backlinks'}; showing {backlinkRows.length}.</p>
          <p>Observed: {provenance(backlinkReply)}.</p>
          {total > backlinkRows.length && <p>Only the first {backlinkRows.length} are shown; additional backlinks are not displayed.</p>}
          {total === 0 ? <p>No backlinks were found in this scope.</p> : <ul>{backlinkRows.map((posting, index) => <li key={`${posting.source.database}:${posting.source.id}:${index}`}>
            <span>{posting.source.database} #{posting.source.id} cites {posting.target.database} #{posting.target.id}.</span>
            {posting.resolution === 'out_of_scope' && <span>Target is outside the read scope; its existence was not checked.</span>}
            {posting.resolution === 'dangling' && <span>Target was not found in the read scope.</span>}
          </li>)}</ul>}
        </>}
      </section>
      <section aria-label="Citation drift">
        <h3>Drift summary</h3>
        <p>The archived filter above applies to backlinks; drift covers the scoped citation index.</p>
        {drift.loading && <p role="status">Reading citation drift.</p>}
        {drift.error && <p role="alert">Citation drift unavailable. {drift.error} {drift.snapshot ? 'Showing the earlier result below.' : 'Refresh to try again.'}</p>}
        {drift.snapshot && <>
          <p>{stale(drift) ? 'Earlier result — refresh for the current selection. ' : ''}Scope: {scopeText(drift.snapshot.reply.scope)}. This report does not apply changes.</p>
          <p>Observed: {provenance(drift.snapshot.reply)}{drift.snapshot.reply.crosslink_revision !== undefined ? `; crosslink revision ${drift.snapshot.reply.crosslink_revision} observed separately` : ''}.</p>
          <ul>{(drift.snapshot.reply.drift ?? []).map((item, index) => {
            const missing = item.missing_total ?? item.missing.length;
            const extra = item.extra_total ?? item.extra.length;
            return <li key={`${item.database}:${index}`}>
              <strong>{item.database || 'Cross-database (included in database totals)'}</strong>
              {item.stored_unavailable ? <span>Stored cross-database links are unavailable; drift cannot be assessed.</span> :
                <span>{missing} missing and {extra} extra citation {missing + extra === 1 ? 'posting' : 'postings'}.</span>}
              <span>Quarantine: {item.quarantined === 'not-observed' ? 'not observed' : item.quarantined}.</span>
            </li>;
          })}</ul>
        </>}
      </section>
    </div>}
  </section>;
}
