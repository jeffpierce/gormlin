import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';

export function DebugModulesPanel({ client, active }: { readonly client: HostClient; readonly active: boolean }) {
  const [config, setConfig] = useState<ConfigView | null>(null); const [draft, setDraft] = useState<string[]>([]);
  const [busy, setBusy] = useState(false); const [message, setMessage] = useState(''); const [error, setError] = useState('');
  const modules = config?.debug_module_registry ?? [];
  const dirty = useMemo(() => JSON.stringify([...draft].sort()) !== JSON.stringify([...(config?.debug_modules ?? [])].sort()), [draft, config]);
  useEffect(() => { if (!active) return; let live = true; client.readConfig().then((value) => { if (live) { setConfig(value); setDraft([...value.debug_modules]); } }).catch((cause) => { if (live) setError(cause instanceof Error ? cause.message : 'Debug configuration could not be read.'); }); return () => { live = false; }; }, [active, client]);
  const toggle = (name: string, checked: boolean) => setDraft((old) => checked ? [...new Set([...old, name])] : old.filter((item) => item !== name));
  const all = draft.includes('all');
  const save = async () => {
    if (!config || !dirty) return; setBusy(true); setError(''); setMessage('');
    try { const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { debug_modules: draft } });
      const next = await client.readConfig(); setConfig(next); setDraft([...next.debug_modules]);
      setMessage(receipt.consumer_errors.length ? `Saved at revision ${receipt.resulting_revision ?? 'not reported'}; consumers reported: ${receipt.consumer_errors.join('; ')}` : `Saved at revision ${receipt.resulting_revision ?? 'unknown'}.`);
    } catch (cause) { setError(cause instanceof Error ? cause.message : 'Debug configuration could not be saved.'); }
    finally { setBusy(false); }
  };
  return <section className="diagnostics__section" aria-labelledby="diagnostics-debug-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-debug-heading">Debug modules</h2><span>Warnings and errors remain available when debug modules are off.</span></div>
    {error && <p className="diagnostics__error" role="alert"><CodedMessage text={error} /></p>}{message && <p role="status">{message}</p>}
    {!config && !error && <p role="status">Reading debug configuration…</p>}
    {config && <fieldset className="diagnostics__modules" disabled={busy}><legend>Choose modules</legend>
      <label><input type="checkbox" checked={all} onChange={(event) => setDraft(event.target.checked ? ['all'] : [])} /> All modules</label>
      {modules.filter((name) => name !== 'all').map((name) => <label key={name}><input type="checkbox" checked={all || draft.includes(name)} disabled={all} onChange={(event) => toggle(name, event.target.checked)} /> {name}</label>)}
    </fieldset>}
    <footer className="diagnostics__footer"><span className={dirty ? 'diagnostics__dirty diagnostics__dirty--on' : 'diagnostics__dirty'} aria-hidden="true"/><span>{dirty ? `${draft.length} unsaved selection${draft.length === 1 ? '' : 's'}` : `Configuration revision ${config?.revision ?? 'not read yet'}`}</span><button type="button" onClick={() => config && setDraft([...config.debug_modules])} disabled={busy || !dirty}>Discard</button><button type="button" onClick={() => void save()} disabled={busy || !dirty}>Save changes</button></footer>
  </section>;
}
