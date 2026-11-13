import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';
import './providerAccounts.css';

/*
 * The project lead's 2026-10-21 ruling: on the OpenAI API route, a model whose pricing has
 * a long-context tier compacts UNDER that tier unless this account opts into
 * the model's full documented input window. One checkbox, saved through the
 * ordinary configuration command; the chat meter names the effect.
 */
export function ProviderAccountFullWindow({ client, accountId, accountLabel, value, revision, onSaved }: {
  readonly client: HostClient; readonly accountId: string; readonly accountLabel: string; readonly value: boolean;
  readonly revision: number; readonly onSaved: () => Promise<boolean>;
}) {
  const [busy, setBusy] = useState(false), [message, setMessage] = useState('');

  const save = async (next: boolean) => {
    if (busy) return;
    setBusy(true); setMessage('');
    try {
      const receipt = await client.applyConfig({ command_id: crypto.randomUUID(), expected_revision: revision,
        patch: { account_full_input_window: { account_id: accountId, full_input_window: next } } });
      if (receipt.outcome !== 'applied') { setMessage(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      const saved = next ? 'Full input window on.' : 'Compacting under the long-context price tier.';
      setMessage(await onSaved() ? saved : `${saved} The account list could not refresh yet.`);
    } catch (error) { setMessage(adminErrorText(error, 'The input window choice could not be saved.')); }
    finally { setBusy(false); }
  };

  return <span className="providerAccounts__shortname">
    <label><input type="checkbox" checked={value} disabled={busy || revision <= 0}
      aria-label={`Use the full input window for ${accountLabel}`} onChange={(event) => void save(event.target.checked)} />
      Use the model’s full input window</label>
    <span className="providerAccounts__meta" title={value
      ? 'On: conversations run to the model’s documented limit; OpenAI bills the whole request at its long-context rate (2× input, 1.5× output) once input passes the tier.'
      : 'Off (default): compacts before input reaches OpenAI’s long-context price tier.'}>{value
      ? 'On: full window, and OpenAI bills more past the tier.'
      : 'Off (default): compacts before the long-context tier.'}</span>
    {message && <span role="status">{message}</span>}
  </span>;
}
