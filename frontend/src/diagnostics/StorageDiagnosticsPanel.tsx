import type { HostDiagnosticsReply } from '../bridge/hostDiagnosticsWire';
import { observedText, record } from './diagnosticValues';

function bytes(value: unknown): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—';
  const units = ['B', 'KiB', 'MiB', 'GiB'];
  let amount = value; let unit = 0;
  while (amount >= 1024 && unit < units.length - 1) { amount /= 1024; unit += 1; }
  return `${unit === 0 ? amount : amount.toFixed(1)} ${units[unit]}`;
}

function when(value: unknown): string {
  if (typeof value !== 'string' || value === '') return '—';
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? value : at.toLocaleString();
}

function homeState(row: Readonly<Record<string, unknown>>): string {
  if (row.error !== undefined) return `unreadable: ${observedText(row.error)}`;
  if (row.exists !== true) return typeof row.note === 'string' ? row.note : 'not created yet';
  if (row.kind === 'file') return `${bytes(row.bytes)}, modified ${when(row.modified_at)}`;
  const truncated = typeof row.entries_truncated_at === 'number' ? ` (counting stopped at ${row.entries_truncated_at})` : '';
  return `${observedText(row.entries)} entries${truncated}`;
}

function Rows({ rows }: { readonly rows: readonly (readonly [string, string])[] }) {
  return <dl className="diagnostics__build">{rows.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>;
}

/** The data root and its homes as the host finds them on disk, and the watched gormlin.json outcome. */
export function StorageDiagnosticsPanel({ reply }: { readonly reply: HostDiagnosticsReply | null }) {
  const storage = reply?.storage; const config = reply?.config_file;
  const homes = Array.isArray(storage?.homes) ? storage.homes.map(record).filter((row) => row !== null) : [];
  const skipped = Array.isArray(config?.skipped) ? config.skipped.map(record).filter((row) => row !== null) : [];
  return <section className="diagnostics__section" aria-labelledby="diagnostics-storage-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-storage-heading">Storage and settings file</h2><span>The data root, each home on disk, and the latest gormlin.json result.</span></div>
    <Rows rows={[
      ['Data root', observedText(storage?.data_root)],
      ['Journal frames (this session)', observedText(storage?.journal_frames)],
    ]} />
    {storage?.journal_error !== undefined && <p className="diagnostics__error">Journal count unavailable: {observedText(storage.journal_error)}</p>}
    {homes.length === 0 ? <p>No homes reported.</p> : <ul>{homes.map((row) => <li key={String(row.name)}>
      <strong>{observedText(row.name)}</strong> · <code>{observedText(row.path)}</code> · {homeState(row)}
    </li>)}</ul>}
    <h3>Settings file (gormlin.json)</h3>
    <p>{observedText(config?.message)}</p>
    {skipped.length > 0 && <ul>{skipped.map((row, index) => <li key={`${String(row.key)}-${index}`}><code>{observedText(row.key || 'gormlin.json')}</code> {observedText(row.detail)}</li>)}</ul>}
    {config?.observed_at !== undefined && <p>Observed {when(config.observed_at)}{typeof config.revision === 'number' ? ` · configuration revision ${config.revision}` : ''}{typeof config.command_id === 'string' ? ` · command ${config.command_id}` : ''}</p>}
  </section>;
}
