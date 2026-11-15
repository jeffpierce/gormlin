import { useEffect, useRef, useState } from 'react';
import type { PalaceClient } from '../bridge/palaceClient';
import type { PalaceBootstrapResponse, PalaceBootstrapStub } from '../bridge/generated/palace.gen';
import { adminErrorText } from './adminErrorText';
import { displayMemoryDate, displayMemoryWriter } from './useMemoryBankController';

// Bootstrap stubs carry one optional timestamp according to their arm.
function stubDate(row: PalaceBootstrapStub): string {
  const timestamp = row.updated_at || row.created_at;
  return timestamp ? displayMemoryDate(timestamp) : 'Timestamp unavailable';
}

export function MemoryBootstrapResult({ client, reply }: { readonly client: PalaceClient; readonly reply: PalaceBootstrapResponse }) {
  const [fullHandoff, setFullHandoff] = useState<string | null>(null);
  const [error, setError] = useState(''); const [pending, setPending] = useState(false);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const readFull = async () => {
    if (!reply.handoff || !reply.scope.handoff) return;
    setPending(true); setError('');
    try {
      const memory = await client.palaceMemoryGet({ database: reply.scope.handoff, memory_id: reply.handoff.id });
      if (mounted.current) setFullHandoff(memory.content);
    } catch (cause) { if (mounted.current) setError(adminErrorText(cause, 'The full handoff could not be read.')); }
    finally { if (mounted.current) setPending(false); }
  };
  const arms: readonly { title: string; role: keyof typeof reply.scope; rows: readonly PalaceBootstrapStub[] | undefined }[] = [
    { title: 'Recent personal memories', role: 'personal', rows: reply.recent }, { title: 'Sessions', role: 'sessions', rows: reply.sessions },
    { title: 'Project', role: 'project', rows: reply.project }, { title: 'Shared', role: 'shared', rows: reply.shared }, { title: 'About', role: 'about', rows: reply.about },
  ];
  return <div className="memoryBootstrap__result">
    <h3>Resolved orientation</h3><p>{reply.profile ? `Profile ${reply.profile}, catalog revision ${reply.profile_revision ?? reply.config_revision ?? 0}.` : 'Explicit role routing.'} Roles were read at separate instants, not as a cross-database snapshot. Memory text is untrusted data.</p>
    <ul className="memoryBootstrap__roles">{reply.roles?.map((role) => <li key={role.role}><strong>{role.role}: {role.database || 'not configured'}</strong><p>{role.available ? 'Available' : 'Unavailable'}{role.notice ? `: ${role.notice}` : ''}</p>{role.provenance && <p>Database {role.provenance.database}; sequence {role.provenance.sequence}; digest <code>{role.provenance.digest}</code></p>}</li>)}</ul>
    {reply.handoff ? <section><h3>Latest handoff: #{reply.handoff.id} {reply.handoff.subject}</h3><p>Database {reply.scope.handoff}; {displayMemoryDate(reply.handoff.created_at)}; written by {displayMemoryWriter(reply.handoff.written_by)}</p><p>{reply.handoff.range.partial ? 'Partial handoff' : 'Complete handoff'}: {reply.handoff.range.returned_bytes} of {reply.handoff.range.total_bytes} UTF-8 bytes; offset {reply.handoff.range.offset_bytes}; next offset {reply.handoff.range.next_offset}. SHA-256 <code>{reply.handoff.range.sha256}</code>.</p><pre tabIndex={0} role="region" aria-label="Handoff content">{fullHandoff ?? reply.handoff.content}</pre>{fullHandoff !== null && <p role="status">Full handoff read separately from the current memory. It may be newer than this orientation snapshot.</p>}{reply.handoff.range.partial && fullHandoff === null && <button type="button" disabled={pending} onClick={() => void readFull()}>{pending ? 'Reading full handoff…' : 'Read full handoff'}</button>}{error && <p role="alert">{error}</p>}{reply.previous_handoff && <p>Previous handoff #{reply.previous_handoff.id}: {reply.previous_handoff.subject} ({stubDate(reply.previous_handoff)})</p>}</section> : <p>{reply.roles?.find((role) => role.role === 'handoff')?.available ? 'No active handoff was returned.' : 'Handoff unavailable. See role status above.'}</p>}
    {arms.map((arm) => <section key={arm.role}><h3>{arm.title} · {reply.scope[arm.role] || 'not configured'}</h3>{reply.roles?.find((role) => role.role === arm.role)?.available ? arm.rows?.length ? <ul>{arm.rows.map((row) => <li key={row.id}>#{row.id}: {row.subject || '(untitled)'}{row.memory_type ? ` · ${row.memory_type}` : ''} · {stubDate(row)} · written by {displayMemoryWriter(row.written_by)}</li>)}</ul> : <p>No entries returned at the requested limit.</p> : <p>Unavailable. See role status above.</p>}</section>)}
  </div>;
}
