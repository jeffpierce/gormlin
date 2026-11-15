import { useState } from 'react';
import type { useArchivedJobs } from './useArchivedJobs';

type Archived = ReturnType<typeof useArchivedJobs>;

/** Legacy partial deletions are files, not fabricated jobs. Keep them until an
 * explicit, named removal; no archive/restore operation can invent an envelope. */
export function BoardOrphanSidecars({ archived }: { archived: Archived }) {
  const [confirming, setConfirming] = useState('');
  const rows = archived.page?.orphan_sidecars ?? [];
  if (rows.length === 0) return null;
  return <section aria-label="Job files without envelopes">
    <h4>Files left by incomplete job deletion</h4>
    <p>The job envelopes are missing. Their kind, title and outcome are unknown. Keep these files for inspection, or explicitly delete them.</p>
    <ul>{rows.map((row) => <li key={row.id}>
      <strong>{row.id}</strong><ul>{row.paths.map((path) => <li key={path}>{path}</li>)}</ul>
      {confirming === row.id ? <>
        <button type="button" disabled={archived.busy.has(row.id)} onClick={() => { setConfirming(''); void archived.remove(row.id); }}>Delete these files for good</button>
        <button type="button" onClick={() => setConfirming('')}>Keep files</button>
      </> : <button type="button" disabled={archived.busy.has(row.id)} onClick={() => setConfirming(row.id)}>Delete leftover files</button>}
      {archived.rowErrors[row.id] && <p role="alert">{archived.rowErrors[row.id]}</p>}
    </li>)}</ul>
    {(archived.page?.orphan_total ?? 0) > rows.length && <p>Showing {rows.length} of {archived.page?.orphan_total} leftover file groups. Removing a group reveals the next group.</p>}
  </section>;
}
