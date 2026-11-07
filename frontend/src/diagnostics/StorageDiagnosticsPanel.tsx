import type { HostDiagnosticsReply } from '../bridge/generated/hostDiagnostics.gen';
import type { HostStorageHome } from '../bridge/generated/hostDiagnostics.gen';
import { observedText } from './diagnosticValues';

function bytes(value: number | undefined): string {
  if (value === undefined || !Number.isFinite(value)) return 'size not reported';
  const units = ['B', 'KiB', 'MiB', 'GiB'];
  let amount = value; let unit = 0;
  while (amount >= 1024 && unit < units.length - 1) { amount /= 1024; unit += 1; }
  return `${unit === 0 ? amount : amount.toFixed(1)} ${units[unit]}`;
}

function when(value: string | undefined): string {
  if (!value) return 'time not reported';
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? value : at.toLocaleString();
}

function homeState(row: HostStorageHome): string {
  if (row.error) return `unreadable: ${row.error}`;
  if (!row.exists) return row.note || 'not created yet';
  if (row.kind === 'file') return `${bytes(row.bytes)}, modified ${when(row.modified_at)}`;
  const truncated = row.entries_truncated_at !== undefined ? ` (counting stopped at ${row.entries_truncated_at})` : '';
  return `${observedText(row.entries)} entries${truncated}`;
}

function Rows({ rows }: { readonly rows: readonly (readonly [string, string])[] }) {
  return <dl className="diagnostics__build">{rows.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>;
}

/** The data root and its homes as the host finds them on disk, and the watched gormlin.json outcome. */
export function StorageDiagnosticsPanel({ reply }: { readonly reply: HostDiagnosticsReply | null }) {
  const storage = reply?.storage; const config = reply?.config_file;
  const homes = storage?.homes ?? [];
  const skipped = config?.skipped ?? [];
  return <section className="diagnostics__section" aria-labelledby="diagnostics-storage-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-storage-heading">Storage and settings file</h2><span>The data root, each home on disk, and the latest gormlin.json result.</span></div>
    <Rows rows={[
      ['Data root', observedText(storage?.data_root)],
      ['Journal frames (this session)', observedText(storage?.journal_frames)],
    ]} />
    {storage?.journal_error && <p className="diagnostics__error">Journal count unavailable: {storage.journal_error}</p>}
    {homes.length === 0 ? <p>No homes reported.</p> : <ul>{homes.map((row) => <li key={row.name}>
      <strong>{row.name}</strong> · <code>{row.path || 'path not reported'}</code> · {homeState(row)}
    </li>)}</ul>}
    <h3>Settings file (gormlin.json)</h3>
    <p>{observedText(config?.message)}</p>
    {skipped.length > 0 && <ul>{skipped.map((row, index) => <li key={`${row.key}-${index}`}><code>{row.key || 'gormlin.json'}</code> {row.detail}</li>)}</ul>}
    {config?.observed_at && <p>Observed {when(config.observed_at)}{config.revision !== undefined ? ` · configuration revision ${config.revision}` : ''}{config.command_id ? ` · command ${config.command_id}` : ''}</p>}
  </section>;
}
