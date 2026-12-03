import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { PalaceCitationClient } from '../bridge/palaceCitationClient';
import type { PalaceCitationsReply } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';
import { CitationResult, citationPage, citationReadError, type CitationAction, type CitationResultState } from './MemoryCitationResult';
import './memoryRelationships.css';
import './memoryCitations.css';

interface Props {
  readonly client: PalaceCitationClient;
  readonly memory: MemoryBankController;
  readonly busy: boolean;
}

const actions = ['backlinks', 'drift', 'dangling'] as const;
const empty = (): CitationResultState => ({ page: null, error: null, loading: false });
const initial = () => ({ backlinks: empty(), drift: empty(), dangling: empty() });

// The parent keys this component by database and memory. A request epoch also
// fences changes to scope, archive choice, and the last saved memory revision.
export function MemoryCitations({ client, memory, busy }: Props) {
  const heading = useId();
  const [open, setOpen] = useState(false);
  const [additional, setAdditional] = useState<readonly string[]>([]);
  const [includeArchived, setIncludeArchived] = useState(false);
  const [results, setResults] = useState(initial);
  const epoch = useRef(0);
  const mounted = useRef(true);
  const scope = [memory.database, ...additional.filter((name) => name !== memory.database)].sort();
  const scopeKey = JSON.stringify(scope);
  const key = JSON.stringify([memory.database, memory.selectedID, scopeKey, includeArchived, memory.draft.updated_at, memory.savedStatus]);
  const currentKey = useRef(key);
  currentKey.current = key;

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; epoch.current++; }; }, []);
  const read = useCallback(async (action: CitationAction, requestEpoch: number, cursor?: string, offset = 0, expectedTotal?: number) => {
    if (memory.selectedID === null || !memory.database || memory.dirty) return;
    const databases: string[] = JSON.parse(scopeKey);
    const current = () => mounted.current && requestEpoch === epoch.current && currentKey.current === key;
    const update = (apply: (prior: CitationResultState) => CitationResultState) =>
      setResults((prior) => ({ ...prior, [action]: apply(prior[action]) }));
    update((prior) => ({ ...prior, loading: true, error: null }));
    try {
      const reply: PalaceCitationsReply = await client.palaceCitations({
        action, databases, include_archived: includeArchived, limit: 50,
        ...(action === 'backlinks' ? { database: memory.database, memory_id: memory.selectedID } : {}),
        ...(cursor ? { cursor } : {}),
      });
      if (!current()) return;
      const page = citationPage(reply, action, databases, key, offset, expectedTotal);
      update(() => ({ page, loading: false, error: null }));
    } catch (cause) {
      if (current()) update((prior) => ({ ...prior, loading: false, error: citationReadError(cause) }));
    }
  }, [client, includeArchived, key, memory.database, memory.dirty, memory.selectedID, scopeKey]);
  const load = useCallback(() => {
    const requestEpoch = ++epoch.current;
    for (const action of actions) void read(action, requestEpoch);
  }, [read]);

  useEffect(() => {
    if (open && !memory.dirty) load();
    else setResults((prior) => ({
      backlinks: { ...prior.backlinks, loading: false },
      drift: { ...prior.drift, loading: false },
      dangling: { ...prior.dangling, loading: false },
    }));
    return () => { epoch.current++; };
  }, [load, memory.dirty, open]);

  const controlsDisabled = busy || memory.dirty;
  const available = new Set(memory.databases.map((item) => item.name));
  const options = [...new Set([...available, ...additional])].filter((name) => name !== memory.database).sort();

  return <section className="memoryRelationships memoryCitations" aria-labelledby={heading}>
    <button id={heading} type="button" className="memoryRelationships__toggle" aria-expanded={open} disabled={busy}
      onClick={() => { epoch.current++; setOpen((value) => !value); }}><span aria-hidden="true">{open ? '-' : '+'}</span> Citations</button>
    {open && <div className="memoryRelationships__body">
      <p>Backlinks to {memory.database} #{memory.selectedID}, citation drift, and dangling citations are read only. Results cover only the selected databases.</p>
      <fieldset className="memoryCitations__scope" disabled={busy}>
        <legend>Databases to read (up to 16)</legend>
        <label><input type="checkbox" checked disabled /> {memory.database} (selected memory)</label>
        {options.map((name) => {
          const selected = additional.includes(name);
          return <label key={name}><input type="checkbox" checked={selected} disabled={!selected && scope.length >= 16}
            onChange={(event) => {
              epoch.current++;
              setAdditional((prior) => event.target.checked ? [...prior, name] : prior.filter((value) => value !== name));
            }} /> {name}{!available.has(name) ? ' (no longer listed; uncheck to remove)' : ''}</label>;
        })}
      </fieldset>
      <label className="memoryCitations__archive"><input type="checkbox" checked={includeArchived} disabled={busy}
        onChange={(event) => { epoch.current++; setIncludeArchived(event.target.checked); }} /> Include archived citing memories in backlinks</label>
      <div className="memoryRelationships__controls"><button type="button" onClick={load}
        disabled={controlsDisabled || actions.some((action) => results[action].loading)}>Refresh citations</button></div>
      {memory.dirty && <p>Save or discard your draft to refresh citations. Earlier results describe the saved memory.</p>}
      {actions.map((action) => <CitationResult key={action} action={action} result={results[action]}
        stale={!!results[action].page && (results[action].page.key !== key || memory.dirty)}
        disabled={controlsDisabled} onPage={(cursor, offset, total) => void read(action, epoch.current, cursor, offset, total)} />)}
    </div>}
  </section>;
}
