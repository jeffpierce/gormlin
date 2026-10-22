import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';
import './providerAccounts.css';

const byteLength = (value: string) => new TextEncoder().encode(value).length;

export function ProviderAccountShortname({ client, accountId, accountLabel, value, explicit, revision, onSaved }: {
  readonly client: HostClient; readonly accountId: string; readonly accountLabel: string; readonly value: string; readonly explicit: boolean;
  readonly revision: number; readonly onSaved: () => Promise<boolean>;
}) {
  const [editing, setEditing] = useState(false), [draft, setDraft] = useState(value);
  const [busy, setBusy] = useState(false), [message, setMessage] = useState('');
  useEffect(() => { if (!editing) setDraft(value); }, [editing, value]);

  const save = async () => {
    if (busy) return;
    if (byteLength(draft) > 48 || /[\u0000-\u001f\u007f-\u009f]/u.test(draft)) {
      setMessage('Use at most 48 UTF-8 bytes without control characters.'); return;
    }
    setBusy(true); setMessage('');
    try {
      const receipt = await client.applyConfig({ command_id: crypto.randomUUID(), expected_revision: revision,
        patch: { account_shortname: { account_id: accountId, shortname: draft } } });
      if (receipt.outcome !== 'applied') {
        setMessage(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return;
      }
      setEditing(false);
      setMessage(await onSaved() ? 'Shortname saved.' : 'Shortname saved; account list could not refresh yet.');
    } catch (error) { setMessage(adminErrorText(error, 'Shortname could not be saved.')); }
    finally { setBusy(false); }
  };

  if (!editing) return <span className="providerAccounts__shortname">
    <span>{value}</span><span className="providerAccounts__meta">{explicit ? 'custom' : 'default'}</span>
    <button type="button" className="providerAccounts__smallAction" onClick={() => { setMessage(''); setEditing(true); }}>Edit shortname</button>
    {message && <span role="status">{message}</span>}
  </span>;

  return <span className="providerAccounts__shortname">
    <label>Account shortname<input aria-label={`Shortname for ${accountLabel}`} value={draft} maxLength={48}
      onChange={(event) => setDraft(event.target.value)} disabled={busy} /></label>
    <button type="button" disabled={busy} onClick={() => void save()}>Save</button>
    <button type="button" disabled={busy} onClick={() => { setEditing(false); setMessage(''); }}>Cancel</button>
    <span className="providerAccounts__meta">Leave blank to restore the provider and route default.</span>
    {message && <span role="alert">{message}</span>}
  </span>;
}
