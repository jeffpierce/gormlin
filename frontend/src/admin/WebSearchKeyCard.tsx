import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useEffect, useId, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';

/** The Brave Search key web_search uses. Write-only: it is saved to the credential store and only its presence is ever shown. */
export function WebSearchKeyCard({ client }: { readonly client: HostClient }) {
  const id = useId();
  const [configured, setConfigured] = useState<boolean | null>(null);
  const [revision, setRevision] = useState(0);
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const read = useCallback(async () => {
    try {
      const view = await client.readConfig();
      setConfigured(view.general.web_search_brave_key_configured); setRevision(view.revision); setError(null);
    } catch (cause) { setError(`The web search key state could not be read: ${adminErrorText(cause, 'Configuration readback failed.')}`); }
  }, [client]);
  useEffect(() => { void read(); }, [read]);

  const apply = async (value: string, done: string) => {
    setBusy(true); setError(null); setStatus(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: revision, patch: { general: { web_search_brave_key: value } } });
      if (receipt.outcome !== 'applied') { setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      setKey(''); await read(); setStatus(done);
    } catch (cause) { setError(adminErrorText(cause, 'The web search key could not be saved.')); }
    finally { setBusy(false); }
  };

  return <section className="adminRuntime__card" aria-labelledby={`${id}-title`}>
    <h2 id={`${id}-title`}>Web search (Brave)</h2>
    <p title="The web_search tool uses a Brave Search API key. It is kept in the credential store and is never shown again. The BRAVE_API_KEY environment variable is used only when no key is saved here.">A Brave key for <code>web_search</code>. Never shown again.</p>
    <p role="status">{configured === null ? 'Reading…' : configured ? 'A Brave key is saved.' : 'No Brave key is saved.'}</p>
    <form className="adminRuntime__inlineForm" onSubmit={(event) => { event.preventDefault(); if (key !== '') void apply(key, 'Brave key saved. The next web search uses it.'); }}>
      <label htmlFor={`${id}-key`}>{configured ? 'Replace Brave API key' : 'Brave API key'}</label>
      <input id={`${id}-key`} type="password" autoComplete="off" spellCheck={false} value={key} onChange={(event) => setKey(event.target.value)} disabled={busy || configured === null} />
      <button type="submit" disabled={busy || key === '' || configured === null} title={key === '' ? 'Type a key first.' : undefined}>{busy ? 'Saving…' : 'Save key'}</button>
      {configured && <button type="button" disabled={busy} onClick={() => { if (window.confirm('Remove the saved Brave key? web_search stops working unless BRAVE_API_KEY is set.')) void apply('', 'Brave key removed.'); }}>Remove key</button>}
    </form>
    {status && !error && <p role="status">{status}</p>}
    {error && <p role="alert" className="adminRuntime__notice"><CodedMessage text={error} /></p>}
  </section>;
}
