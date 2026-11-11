import { CodedMessage } from '../shell/CodedMessage';
import { useState, type FormEvent } from 'react';
import type { PalaceClient } from '../bridge/palaceClient';
import type { PalaceDatabaseCreate } from '../bridge/generated/palace.gen';
import type { MemoryBankController } from './useMemoryBankController';

interface Props {
  readonly client: Pick<PalaceClient, 'palaceDatabaseCreate'>;
  readonly controller: MemoryBankController;
  readonly blocked: boolean;
  readonly onBusyChange: (busy: boolean) => void;
}

const codeOf = (cause: unknown): string => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string' ? cause.code : '';
const detailOf = (cause: unknown): string => cause instanceof Error ? cause.message : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The database creation outcome is unknown.';
const reservedName = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])$/i;
const validName = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;

export function MemoryDatabaseCreate({ client, controller, blocked, onBusyChange }: Props) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [sending, setSending] = useState(false);
  const [pending, setPending] = useState<PalaceDatabaseCreate | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const descriptionBytes = new TextEncoder().encode(description).length;

  const send = async (request: PalaceDatabaseCreate) => {
    setPending(request); setSending(true); onBusyChange(true); setError(null); setStatus(null);
    try {
      const receipt = await client.palaceDatabaseCreate(request);
      // The durable receipt resolves command uncertainty. Catalog readback is
      // separate and must be observed before selecting the new database.
      setPending(null);
      const observed = await controller.refreshDatabases(receipt.database.name);
      setStatus(observed
        ? `Created ${receipt.database.name}; it is selected in the saved database list.`
        : `Created ${receipt.database.name} at ${receipt.saved_at}. Refresh the database list to check its current availability.`);
      if (observed) { setName(''); setDescription(''); }
    } catch (cause) {
      const code = codeOf(cause);
      if (code === 'ERR-COMMIT-CONFLICT' || code === 'ERR-PROTOCOL-UNQUALIFIED') setPending(null);
      setError(`${code ? `${code}: ` : ''}${detailOf(cause)}`);
    } finally { setSending(false); onBusyChange(false); }
  };

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (pending || blocked || sending) return;
    const nextName = name.trim();
    if (!validName.test(nextName) || reservedName.test(nextName)) {
      setError('Use 1–64 letters, numbers, underscores or hyphens, starting with a letter or number. Windows device names are reserved.');
      return;
    }
    if (descriptionBytes > 256) { setError('Description must be at most 256 UTF-8 bytes.'); return; }
    const commandID = globalThis.crypto?.randomUUID?.();
    if (!commandID) { setError('Secure command IDs are unavailable.'); return; }
    void send({ command_id: commandID, name: nextName, description });
  };

  return <details className="memoryBank__databaseCreate">
    <summary>Create database</summary>
    <form onSubmit={submit}>
      <div className="memoryBank__databaseCreateFields">
        <label>Name<input value={name} onChange={(event) => { setName(event.target.value); setError(null); }} disabled={blocked || sending || pending !== null} maxLength={64} required autoComplete="off" placeholder="agents" /></label>
        <label>Description<input value={description} onChange={(event) => { setDescription(event.target.value); setError(null); }} disabled={blocked || sending || pending !== null} maxLength={256} autoComplete="off" /></label>
      </div>
      <div className="memoryBank__databaseCreateActions">
        <button type="submit" disabled={blocked || sending || pending !== null || !name.trim() || descriptionBytes > 256}>{sending ? 'Creating…' : 'Create database'}</button>
        {pending && !sending && <button type="button" onClick={() => void send(pending)} disabled={blocked}>Retry same command</button>}
        <button type="button" onClick={() => void controller.refreshDatabases()} disabled={blocked || sending}>Refresh databases</button>
      </div>
      {blocked && controller.dirty && <p className="memoryBank__databaseCreateHint" title="Save or discard the current memory draft before creating and selecting a database.">Save or discard your memory draft first.</p>}
      {error && <p className="memoryBank__notice memoryBank__notice--error" role="alert"><CodedMessage text={error} /></p>}
      {status && <p className="memoryBank__notice memoryBank__notice--status" role="status">{status}</p>}
    </form>
  </details>;
}
