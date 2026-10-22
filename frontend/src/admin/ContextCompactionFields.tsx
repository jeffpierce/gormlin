import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView, ContextCompactionSettings } from '../bridge/requestPolicyWire';
import { adminErrorText } from './adminErrorText';

type Draft = { reserve: string; margin: string; warn: string; hard: string };
const fromSettings = (settings: ContextCompactionSettings): Draft => ({ reserve: String(settings.blorp_reserve_tokens), margin: String(settings.window_margin_fraction), warn: String(settings.warn_at), hard: String(settings.hard_at) });

export function ContextCompactionFields({ client, config, onApplied }: { readonly client: HostClient; readonly config: ConfigView; readonly onApplied: () => Promise<void> }) {
  const [draft, setDraft] = useState(() => fromSettings(config.general.context_compaction));
  const [saved, setSaved] = useState(() => fromSettings(config.general.context_compaction));
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  useEffect(() => { const next = fromSettings(config.general.context_compaction); setDraft(next); setSaved(next); }, [config.general.context_compaction]);
  const dirty = Object.keys(draft).some((key) => draft[key as keyof Draft] !== saved[key as keyof Draft]);
  const save = async () => {
    const reserve = Number(draft.reserve), margin = Number(draft.margin), warn = Number(draft.warn), hard = Number(draft.hard);
    if (draft.reserve.trim() === '' || !Number.isSafeInteger(reserve) || reserve < 0) { setError('Blorp reserve must be a nonnegative whole token count.'); return; }
    if (![margin, warn, hard].every(Number.isFinite) || margin < 0 || warn < 0 || hard <= 0 || warn > hard || hard > 1) { setError('Fractions must satisfy margin ≥ 0 and 0 ≤ warn ≤ hard ≤ 1, with hard above 0.'); return; }
    setBusy(true); setError(''); setMessage('');
    try {
      const policy = { blorp_reserve_tokens: reserve, window_margin_fraction: margin, warn_at: warn, hard_at: hard };
      const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { general: { context_compaction: policy } } });
      if (receipt.outcome !== 'applied') { setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      await onApplied(); setMessage(`Context compaction settings applied as revision ${receipt.resulting_revision ?? receipt.observed_revision}.`);
    } catch (cause) { setError(adminErrorText(cause, 'The settings host reply was unavailable.')); }
    finally { setBusy(false); }
  };
  const fields = [
    { key: 'reserve' as const, label: 'Blorp reserve (tokens)', step: '1', min: '0', help: 'Part of F in usable context W − F. Default 48000 tokens, configurable for smaller model windows; this is a reserve setting, not a provider observation.' },
    { key: 'margin' as const, label: 'Window margin (fraction)', step: '0.01', min: '0', help: 'Additional fraction of W included in F. Default 0.10.' },
    { key: 'warn' as const, label: 'Warn at (fraction)', step: '0.01', min: '0', help: 'At this fill of usable capacity, the context stamp recommends controlled compaction. Default 0.9.' },
    { key: 'hard' as const, label: 'Hard at (fraction)', step: '0.01', min: '0.01', max: '1', help: 'At this fill of usable capacity, automatic summarize is triggered. Default 1.0.' },
  ];
  return <section className="generalPanel__section" aria-labelledby="general-section-context-compaction">
    <div className="generalPanel__sectionHead"><h3 id="general-section-context-compaction">Context compaction</h3><span>How usable context is measured and when compaction is recommended. Usable capacity is W − F.</span></div>
    <div className="generalPanel__grid">{fields.map((field) => <div className={`generalPanel__field${draft[field.key] !== saved[field.key] ? ' generalPanel__field--dirty' : ''}`} style={{ gridColumn: 'span 3' }} key={field.key}>
      <label className="generalPanel__label" htmlFor={`general-context-compaction-${field.key}`}>{field.label}<span className="generalPanel__dirty" aria-label={draft[field.key] !== saved[field.key] ? 'Unsaved change' : undefined} /></label>
      <input id={`general-context-compaction-${field.key}`} type="number" className="generalPanel__control" min={field.min} max={field.max} step={field.step} value={draft[field.key]} onChange={(event) => { setDraft({ ...draft, [field.key]: event.target.value }); setMessage(''); }} disabled={busy} />
      <span className="generalPanel__help">{field.help}</span>
    </div>)}</div>
    {error && <p className="generalPanel__capability" role="alert">{error}</p>}{message && <p className="generalPanel__srOnly" role="status">{message}</p>}
    <footer className="generalPanel__footer"><span>{dirty ? 'Unsaved context compaction changes' : 'Context compaction settings saved'}</span><button type="button" onClick={() => setDraft(saved)} disabled={busy || !dirty}>Discard</button><button type="button" onClick={() => void save()} disabled={busy || !dirty}>Save context settings</button></footer>
  </section>;
}
