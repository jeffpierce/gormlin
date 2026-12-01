import { useEffect, useMemo, useState } from 'react';
import { artifactImageSrc } from '../shell/transcriptToolResultParsing';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ArtifactClient, ArtifactFamily, ArtifactReceipt } from './artifactTypes';
import { parseArtifactReceipt } from './artifactTypes';
import { ARTIFACT_FAMILIES, isArtifactFamily } from './artifactTypes';
import { artifactFailure } from './artifactHelpers';
import { ArtifactInline } from './ArtifactInline';
import { ArtifactViewer } from './ArtifactViewer';
import './artifacts.css';

export function ArtifactLibrary({ client, conversation }: { client: ArtifactClient; conversation?: string }) {
  const [scope, setScope] = useState<'chat' | 'all'>('chat');
  const [family, setFamily] = useState<ArtifactFamily | ''>('');
  const [search, setSearch] = useState('');
  const [items, setItems] = useState<readonly ArtifactReceipt[]>([]);
  const [selected, setSelected] = useState<ArtifactReceipt | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  useEffect(() => {
    let active = true; setLoading(true); setError('');
    if (scope === 'chat' && !conversation) { setItems([]); setSelected(null); setLoading(false); return () => { active = false; }; }
    const query = { ...(scope === 'chat' ? { conversation } : {}), ...(family ? { family } : {}), ...(search.trim() ? { search: search.trim() } : {}) };
    void client.list(query).then((rows) => {
      if (!active) return;
      const parsed = rows.map((row) => parseArtifactReceipt(row));
      for (const [index, row] of parsed.entries()) if (!row) {
        const raw = rows[index] as unknown as Record<string, unknown>;
        reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause: 'receipt_invalid',
          fields: { digest: typeof raw?.digest === 'string' ? raw.digest : 'unavailable', family: typeof raw?.family === 'string' ? raw.family : 'unknown', size: typeof raw?.size === 'number' ? raw.size : 0 } });
      }
      const sorted = parsed.filter((row): row is ArtifactReceipt => row !== null).sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
      setItems(sorted); setSelected((prior) => prior ? sorted.find((item) => item.id === prior.id) ?? sorted[0] ?? null : sorted[0] ?? null);
    }).catch((cause: unknown) => {
      if (!active) return;
      const digest = '0'.repeat(64);
      reportActiveUIEvent({ level: 'warn', event: 'artifact.render_failed', surface: 'chat', cause: cause instanceof Error ? cause.message || cause.name : 'list_failed',
        fields: { digest, family: family || 'all', size: 0 } });
      setError('Artifacts could not be loaded. Try again in a moment.');
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [client, scope, family, search, conversation]);
  const selectedItem = selected ? items.find((item) => item.id === selected.id) ?? selected : null;
  const familyOptions = useMemo(() => ARTIFACT_FAMILIES, []);
  return <main className="gormlinArtifactLibrary" aria-label="Artifact library">
    <header className="gormlinArtifactLibrary__filters"><h2>Artifacts</h2>
      <div role="group" aria-label="Artifact scope">
        <button type="button" aria-pressed={scope === 'chat'} onClick={() => setScope('chat')}>This chat</button>
        <button type="button" aria-pressed={scope === 'all'} onClick={() => setScope('all')}>All chats</button>
      </div>
      <label>Family <select value={family} onChange={(event) => setFamily(isArtifactFamily(event.target.value) ? event.target.value : '')}>
        <option value="">All families</option>{familyOptions.map((value) => <option key={value} value={value}>{value}</option>)}</select></label>
      <label>Search artifacts <input type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Title or filename" /></label>
    </header>
    {error && <p role="alert">{error}</p>}
    {loading ? <p role="status">Loading artifacts…</p> : items.length === 0 ? <p>No artifacts found for these filters.</p> : <div className="gormlinArtifactLibrary__layout">
      <section className="gormlinArtifactLibrary__grid" aria-label="Artifact results">
        {items.map((item) => <div key={item.id} className={item.id === selectedItem?.id ? 'gormlinArtifactLibrary__item is-selected' : 'gormlinArtifactLibrary__item'}>
          <button className="gormlinArtifactLibrary__select" type="button" onClick={() => setSelected(item)} aria-label={`View ${item.title}`}>{item.title}</button>
          <ArtifactInline receipt={item} client={client} onOpen={() => setSelected(item)} />
        </div>)}
      </section>
      {selectedItem && <ArtifactViewer key={selectedItem.id} receipt={selectedItem} client={client} />}
    </div>}
  </main>;
}
