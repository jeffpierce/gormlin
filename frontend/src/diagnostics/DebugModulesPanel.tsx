import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useMemo, useRef, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';

export function DebugModulesPanel({ client, active }: { readonly client: HostClient; readonly active: boolean }) {
  const [config, setConfig] = useState<ConfigView | null>(null); const [draft, setDraft] = useState<string[]>([]);
  const [busy, setBusy] = useState(false); const [message, setMessage] = useState(''); const [error, setError] = useState('');
  const lifecycle = useRef(0); const saving = useRef(false); const edited = useRef(false);
  const pending = useRef<{ command_id: string; expected_revision: number; patch: { debug_modules: string[] } } | null>(null);
  const modules = config?.debug_module_registry ?? [];
  const dirty = useMemo(() => JSON.stringify([...draft].sort()) !== JSON.stringify([...(config?.debug_modules ?? [])].sort()), [draft, config]);
  useEffect(() => {
    const epoch = ++lifecycle.current;
    if (!active) return;
    // Reads now and on every pushed config revision; a draft the operator has edited is kept.
    const stop = subscribePushedRead(client, 'config', () => client.readConfig().then((value) => {
      if (epoch !== lifecycle.current || saving.current) return;
      setConfig(value); if (!edited.current) setDraft([...value.debug_modules]);
    }).catch((cause) => { if (epoch === lifecycle.current) setError(cause instanceof Error ? cause.message : 'Debug configuration could not be read.'); }));
    return () => { stop(); lifecycle.current += 1; };
  }, [active, client]);
  const changeDraft = (next: string[]) => { edited.current = true; pending.current = null; setDraft(next); setMessage(''); };
  const toggle = (name: string, checked: boolean) => changeDraft(checked ? [...new Set([...draft, name])] : draft.filter((item) => item !== name));
  const all = draft.includes('all');
  const save = async () => {
    if (!config || !dirty || saving.current) return;
    const epoch = lifecycle.current; const live = () => lifecycle.current === epoch;
    saving.current = true; setBusy(true); setError(''); setMessage('');
    const command = pending.current ?? { command_id: crypto.randomUUID(), expected_revision: config.revision, patch: { debug_modules: [...draft] } };
    pending.current = command;
    try {
      const receipt = await client.applyConfig(command);
      if (!live()) return;
      if (receipt.outcome !== 'applied') {
        pending.current = null;
        setError(`Debug configuration was not saved (${receipt.error_code ?? receipt.outcome}). Your selection is kept; review it and retry.`);
        try { const next = await client.readConfig(); if (live()) setConfig(next); }
        catch { if (live()) setError(`Debug configuration was not saved (${receipt.error_code ?? receipt.outcome}); the current revision could not be read. Your selection is kept.`); }
        return;
      }
      pending.current = null;
      if (receipt.resulting_revision !== null) setConfig({ ...config, revision: receipt.resulting_revision, debug_modules: [...command.patch.debug_modules] });
      edited.current = false;
      const saved = `Saved at revision ${receipt.resulting_revision ?? 'not reported'}.`;
      setMessage(`${saved}${receipt.consumer_errors.length ? ` Consumers reported: ${receipt.consumer_errors.join('; ')}.` : ''} Reading current configuration...`);
      try {
        const next = await client.readConfig(); if (!live()) return;
        setConfig(next); setDraft([...next.debug_modules]); edited.current = false;
        setMessage(`${saved} Current configuration read at revision ${next.revision}.${receipt.consumer_errors.length ? ` Consumers reported: ${receipt.consumer_errors.join('; ')}` : ''}`);
      } catch { if (live()) { setMessage(saved); setError('Saved, but current configuration could not be read. Your selection is kept. Reopen this panel to read it again.'); } }
    } catch (cause) { if (live()) setError(`Save outcome is unconfirmed. Your selection is kept; retry uses the same command. ${cause instanceof Error ? cause.message : 'Host request failed.'}`); }
    finally { saving.current = false; setBusy(false); }
  };
  return <section className="diagnostics__section" aria-labelledby="diagnostics-debug-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-debug-heading">Debug modules</h2><span>With debug modules off, the logging Level (default warn) decides what is written; any debug module on keeps rolled log segments for the last 6 hours or 256 MiB compressed, whichever is smaller.</span></div>
    {error && <p className="diagnostics__error" role="alert"><CodedMessage text={error} /></p>}{message && <p role="status">{message}</p>}
    {!config && !error && <p role="status">Reading debug configuration…</p>}
    {config && <fieldset className="diagnostics__modules" disabled={busy}><legend>Choose modules</legend>
      <label><input type="checkbox" checked={all} onChange={(event) => changeDraft(event.target.checked ? ['all'] : [])} /> All modules</label>
      {modules.filter((name) => name !== 'all').map((name) => <label key={name}><input type="checkbox" checked={all || draft.includes(name)} disabled={all} onChange={(event) => toggle(name, event.target.checked)} /> {name}</label>)}
    </fieldset>}
    <footer className="diagnostics__footer"><span className={dirty ? 'diagnostics__dirty diagnostics__dirty--on' : 'diagnostics__dirty'} aria-hidden="true"/><span>{dirty ? `${draft.length} unsaved selection${draft.length === 1 ? '' : 's'}` : `Configuration revision ${config?.revision ?? 'not read yet'}`}</span><button type="button" onClick={() => { if (config) { changeDraft([...config.debug_modules]); edited.current = false; } }} disabled={busy || !dirty}>Discard</button><button type="button" onClick={() => void save()} disabled={busy || !dirty}>Save changes</button></footer>
  </section>;
}
