import { useEffect, useMemo, useState } from 'react';
import { reportRenderFailure, reportRenderOk } from './artifactFailureGate';
import { setAutoOpen, useAutoOpen } from './artifactPreferences';
import type { ArtifactClient, ArtifactFamily, ArtifactReceipt } from './artifactTypes';
import { ARTIFACT_FAMILIES, isArtifactFamily, parseArtifactReceipt } from './artifactTypes';
import { formatArtifactSize } from './artifactHelpers';
import { ArtifactViewer } from './ArtifactViewer';
import { useStableReceipt } from './useStableReceipt';
import './artifacts.css';

/**
 * The Artifacts tab: this chat's artifacts (or all chats'), newest first, and a viewer for the chosen one. With no choice
 * made the newest is shown. `selected`/`onSelect` let the shell own the choice (an Open click in chat chooses here);
 * `refreshKey` reads the list again when a new artifact was created while the tab is open.
 */
export function ArtifactLibrary({ client, conversation, selected, onSelect, refreshKey = 0 }: {
  client: ArtifactClient; conversation?: string; selected?: ArtifactReceipt | null;
  onSelect?: (receipt: ArtifactReceipt) => void; refreshKey?: number;
}) {
  const [scope, setScope] = useState<'chat' | 'all'>('chat');
  const [family, setFamily] = useState<ArtifactFamily | ''>('');
  const [search, setSearch] = useState('');
  const [items, setItems] = useState<readonly ArtifactReceipt[]>([]);
  const [local, setLocal] = useState<ArtifactReceipt | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const autoOpen = useAutoOpen();
  useEffect(() => {
    let active = true; setLoading(true); setError('');
    if (scope === 'chat' && !conversation) { setItems([]); setLoading(false); return () => { active = false; }; }
    const query = { ...(scope === 'chat' ? { conversation } : {}), ...(family ? { family } : {}), ...(search.trim() ? { search: search.trim() } : {}) };
    void client.list(query).then((rows) => {
      if (!active) return;
      reportRenderOk({ stage: 'list' });
      const parsed = rows.map((row) => parseArtifactReceipt(row));
      for (const [index, row] of parsed.entries()) if (!row) {
        const raw = rows[index] as unknown as Record<string, unknown>;
        reportRenderFailure('receipt_invalid', 'shell', { digest: typeof raw?.digest === 'string' ? raw.digest : 'unavailable', family: typeof raw?.family === 'string' ? raw.family : 'unknown', size: typeof raw?.size === 'number' ? raw.size : 0, surface: 'artifacts_tab' });
      }
      setItems(parsed.filter((row): row is ArtifactReceipt => row !== null).sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)));
    }).catch((cause: unknown) => {
      if (!active) return;
      reportRenderFailure(cause instanceof Error ? cause.message || cause.name : 'list_failed', 'shell', { digest: 'unavailable', family: family || 'all', size: 0, surface: 'artifacts_tab' }, 'list');
      setError('Artifacts could not be loaded. Try again in a moment.');
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [client, scope, family, search, conversation, refreshKey]);
  const chosen = selected !== undefined ? selected : local;
  const shown = useStableReceipt(chosen ? items.find((item) => item.id === chosen.id) ?? chosen : items[0] ?? null);
  const choose = (item: ArtifactReceipt): void => { setLocal(item); onSelect?.(item); };
  const familyOptions = useMemo(() => ARTIFACT_FAMILIES, []);
  return <main className="gormlinArtifactLibrary" aria-label="Artifact library">
    <header className="gormlinArtifactLibrary__filters"><h2>Artifacts</h2>
      <div role="group" aria-label="Artifact scope">
        <button type="button" aria-pressed={scope === 'chat'} onClick={() => setScope('chat')}>This chat</button>
        <button type="button" aria-pressed={scope === 'all'} onClick={() => setScope('all')}>All chats</button>
      </div>
      <label>Family <select value={family} onChange={(event) => setFamily(isArtifactFamily(event.target.value) ? event.target.value : '')}>
        <option value="">All families</option>{familyOptions.map((value) => <option key={value} value={value}>{value}</option>)}</select></label>
      <label><input type="checkbox" checked={autoOpen} onChange={(event) => setAutoOpen(event.target.checked)} /> Open text artifacts automatically</label>
      <input className="gormlinArtifactLibrary__search" type="search" aria-label="Search artifacts" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Search title or filename" />
    </header>
    {error && <p role="alert">{error}</p>}
    {loading && items.length === 0 ? <p role="status">Loading artifacts…</p> : items.length === 0 && !shown ? <p>No artifacts found for these filters.</p> : <div className="gormlinArtifactLibrary__layout">
      <ul className="gormlinArtifactLibrary__list" aria-label="Artifact results">
        {items.map((item) => <li key={item.id} className={item.id === shown?.id ? 'gormlinArtifactLibrary__item is-selected' : 'gormlinArtifactLibrary__item'}>
          <button type="button" onClick={() => choose(item)} aria-label={`View ${item.title}`} aria-current={item.id === shown?.id}>
            <strong>{item.title}</strong><span>{item.family} · {formatArtifactSize(item.size)}{item.version > 1 ? ` · v${item.version}` : ''}</span>
          </button>
        </li>)}
      </ul>
      {shown && <ArtifactViewer key={shown.id} receipt={shown} client={client} surface="artifacts_tab" />}
    </div>}
  </main>;
}
