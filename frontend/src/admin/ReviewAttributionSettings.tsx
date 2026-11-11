import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import { adminErrorText } from './adminErrorText';

export function ReviewAttributionSettings({ client }: { readonly client: HostClient }) {
  const [config, setConfig] = useState<ConfigView | null>(null);
  const [linesText, setLinesText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const read = async () => {
    const next = await client.readConfig();
    setConfig(next);
    setLinesText(next.review_co_author_lines.join('\n'));
  };

  useEffect(() => {
    let live = true;
    client.readConfig().then((next) => {
      if (live) { setConfig(next); setLinesText(next.review_co_author_lines.join('\n')); setError(null); }
    }).catch((cause) => {
      if (live) setError(adminErrorText(cause, 'Review attribution settings could not be read.'));
    });
    return () => { live = false; };
  }, [client]);

  const lines = linesText.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
  const dirty = config !== null && JSON.stringify(lines) !== JSON.stringify(config.review_co_author_lines);
  const save = async () => {
    if (!config || busy) return;
    setBusy(true); setError(null); setStatus(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { review_co_author_lines: lines } });
      if (receipt.outcome !== 'applied' || receipt.resulting_revision === null) {
        setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`);
        return;
      }
      const revision = receipt.resulting_revision;
      setStatus(`Review attribution saved at configuration revision ${revision}.`);
      try { await read(); }
      catch (cause) { setError(`Saved at revision ${revision}, but readback failed: ${adminErrorText(cause, 'the settings could not be read.')}`); }
    } catch (cause) {
      setError(adminErrorText(cause, 'Review attribution settings could not be saved.'));
    } finally { setBusy(false); }
  };

  const discard = () => {
    if (config) setLinesText(config.review_co_author_lines.join('\n'));
    setError(null); setStatus(null);
  };

  return <div className="adminRuntime__card" aria-labelledby="review-attribution-heading">
    <h2 id="review-attribution-heading">Review commit attribution</h2>
    <p className="adminRuntime__help" title="Add complete Git trailer lines, one per line. Leave the list empty to add no co-author trailer to review commits.">One full Git trailer per line. Empty adds none.</p>
    <label className="adminRuntime__field" htmlFor="review-co-author-lines">Co-author trailer lines
      <textarea id="review-co-author-lines" value={linesText} onChange={(event) => { setLinesText(event.target.value); setStatus(null); }} disabled={busy} rows={4} spellCheck={false} placeholder="Co-Authored-By: Name &lt;email@example.com&gt;" />
    </label>
    <p className="adminRuntime__help" title="Use the full form Co-Authored-By: Name &lt;email@example.com&gt;. The operator owns the identity shown in each landed commit.">Use the full form <code>Co-Authored-By: Name &lt;email@example.com&gt;</code>.</p>
    <button type="button" onClick={discard} disabled={busy || !dirty}>Discard</button>
    <button type="button" onClick={() => void save()} disabled={busy || !config || !dirty}>{busy ? 'Saving…' : 'Save attribution'}</button>
    {error && <p role="alert" className="adminRuntime__cause"><CodedMessage text={error} /></p>}
    {status && <p role="status" className="adminRuntime__status">{status}</p>}
  </div>;
}
