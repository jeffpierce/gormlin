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

function Rows({ rows }: { readonly rows: readonly (readonly [string, string])[] }) {
  return <dl className="diagnostics__build">{rows.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>;
}

/** Ledger size, journal compaction, verified backups and the watched gormlin.json outcome, as the host reports them. */
export function StorageDiagnosticsPanel({ reply }: { readonly reply: HostDiagnosticsReply | null }) {
  const storage = reply?.storage; const config = reply?.config_file;
  const ledger = record(storage?.ledger); const journal = record(storage?.journal);
  const compaction = record(storage?.journal_compaction); const last = record(compaction?.last_pass);
  const backups = Array.isArray(storage?.backups) ? storage.backups.map(record).filter((row) => row !== null) : [];
  const skipped = Array.isArray(config?.skipped) ? config.skipped.map(record).filter((row) => row !== null) : [];
  return <section className="diagnostics__section" aria-labelledby="diagnostics-storage-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-storage-heading">Storage and settings file</h2><span>Ledger size, journal compaction, backups and the latest gormlin.json result.</span></div>
    {storage?.ledger_error !== undefined && <p className="diagnostics__error">Ledger size unavailable: {observedText(storage.ledger_error)}</p>}
    <Rows rows={[
      ['Ledger file', bytes(ledger?.file_bytes)], ['Write-ahead log', bytes(ledger?.wal_bytes)],
      ['Free space inside the file', `${bytes(ledger?.free_bytes)} (returned to disk at the next start once it passes 64 MiB and a quarter of the file)`],
      ['Schema version', `${observedText(ledger?.schema_version)} (this build opens up to ${observedText(storage?.max_schema)})`],
      ['Journal frames', `${observedText(journal?.frames)} (${observedText(journal?.stream_frames)} stream)`],
      ['Delivery rows', observedText(journal?.deliveries)],
      ['Compacted so far', `${observedText(journal?.compacted_operations)} finished turns, ${observedText(journal?.compacted_frames)} delta frames, ${bytes(journal?.compacted_payload_bytes)}`],
      ['Last compaction pass', last ? `${when(last.finished_at)}: ${observedText(last.frames)} frames, ${bytes(last.payload_bytes)}${last.remaining === true ? ' (more pending)' : ''}` : 'Not run yet this session'],
      ['Next compaction pass', when(compaction?.next_pass_at)],
    ]} />
    {typeof compaction?.last_error === 'string' && <p className="diagnostics__error">Journal compaction failed: {compaction.last_error}</p>}
    {storage?.journal_error !== undefined && <p className="diagnostics__error">Journal counts unavailable: {observedText(storage.journal_error)}</p>}
    <h3>Ledger backups</h3>
    <p>Folder: <code>{observedText(storage?.backup_dir)}</code>. A verified copy is taken before every schema upgrade. To go back to one, quit Gormlin and run <code>gormlin --restore-ledger=latest</code> (or a file path); the replaced ledger is kept, not deleted.</p>
    {storage?.backups_error !== undefined && <p className="diagnostics__error">Backups unreadable: {observedText(storage.backups_error)}</p>}
    <p>Set aside by restores: <code>{observedText(storage?.replaced_dir)}</code> holds {observedText(storage?.replaced_files ?? 0)} files, {bytes(storage?.replaced_bytes ?? 0)} (replaced ledgers and transcript folders; Gormlin keeps them until you remove them).</p>
    {storage?.replaced_error !== undefined && <p className="diagnostics__error">Set-aside folder unreadable: {observedText(storage.replaced_error)}</p>}
    {backups.length === 0 ? <p>No backups yet.</p> : <ul>{backups.map((row) => <li key={String(row.name)}>
      {when(row.taken_at)} · schema {observedText(row.schema_version)} · {bytes(row.bytes)} · <code>{observedText(row.name)}</code>
      {row.manifest_error ? <span> · {observedText(row.manifest_error)}</span> : null}
    </li>)}</ul>}
    <h3>Settings file (gormlin.json)</h3>
    <p>{observedText(config?.message)}</p>
    {skipped.length > 0 && <ul>{skipped.map((row, index) => <li key={`${String(row.key)}-${index}`}><code>{observedText(row.key || 'gormlin.json')}</code> {observedText(row.detail)}</li>)}</ul>}
    {config?.observed_at !== undefined && <p>Observed {when(config.observed_at)}{typeof config.revision === 'number' ? ` · configuration revision ${config.revision}` : ''}{typeof config.command_id === 'string' ? ` · command ${config.command_id}` : ''}</p>}
  </section>;
}
