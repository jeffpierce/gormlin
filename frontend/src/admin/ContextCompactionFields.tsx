import type { ContextCompactionSettings } from '../bridge/configClient';

/*
 * Context compaction fields. They belong to Admin › General's one draft and its
 * one Save (project lead, 2026-10-22: this section had its own footer and its own apply,
 * so two sticky save bars stacked and covered "Open setup wizard"). The panel
 * owns state, validation and the apply; this only renders the fields.
 */
export type CompactionDraft = { reserve: string; margin: string; warn: string; hard: string };

export const compactionDraft = (settings: ContextCompactionSettings): CompactionDraft => ({
  reserve: String(settings.blorp_reserve_tokens), margin: String(settings.window_margin_fraction),
  warn: String(settings.warn_at), hard: String(settings.hard_at),
});

export const compactionDirty = (draft: CompactionDraft, saved: CompactionDraft): boolean =>
  (Object.keys(draft) as (keyof CompactionDraft)[]).some((key) => draft[key] !== saved[key]);

/** The settings to apply, or the sentence that says why they can't be. */
export function compactionPolicy(draft: CompactionDraft): ContextCompactionSettings | string {
  const reserve = Number(draft.reserve), margin = Number(draft.margin), warn = Number(draft.warn), hard = Number(draft.hard);
  if (draft.reserve.trim() === '' || !Number.isSafeInteger(reserve) || reserve < 0) return 'Handoff reserve must be a whole number of tokens, zero or more.';
  if (![margin, warn, hard].every(Number.isFinite) || margin < 0 || warn < 0 || hard <= 0 || warn > hard || hard > 1) return 'Compaction fractions must satisfy margin ≥ 0 and 0 ≤ warn ≤ hard ≤ 1, with hard above 0.';
  return { blorp_reserve_tokens: reserve, window_margin_fraction: margin, warn_at: warn, hard_at: hard };
}

const FIELDS = [
  { key: 'reserve' as const, label: 'Handoff reserve (tokens)', step: '1', min: '0', help: 'Tokens kept free for handoff notes. Default 48000.', detail: 'Tokens kept free in the model’s window for the agent’s handoff notes, so they are not counted as usable context. Default 48000; lower it for models with small windows.' },
  { key: 'margin' as const, label: 'Window margin (fraction)', step: '0.01', min: '0', help: 'Extra window share not counted as usable. Default 0.10.', detail: 'An extra share of the window, on top of the handoff reserve, that is not counted as usable. Default 0.10.' },
  { key: 'warn' as const, label: 'Warn at (fraction)', step: '0.01', min: '0', help: 'Compaction is recommended at this fill. Default 0.9.', detail: 'At this fill of usable capacity, the context stamp recommends controlled compaction. Default 0.9.' },
  { key: 'hard' as const, label: 'Hard at (fraction)', step: '0.01', min: '0.01', max: '1', help: 'Automatic summarize starts at this fill. Default 1.0.', detail: 'At this fill of usable capacity, automatic summarize is triggered. Default 1.0.' },
];

export function ContextCompactionFields({ draft, saved, disabled, unsavedBadge, onChange }: {
  readonly draft: CompactionDraft; readonly saved: CompactionDraft; readonly disabled: boolean;
  readonly unsavedBadge: boolean; readonly onChange: (next: CompactionDraft) => void;
}) {
  return <section className="generalPanel__section" aria-labelledby="general-section-context-compaction">
    <div className="generalPanel__sectionHead"><h3 id="general-section-context-compaction">Context compaction{unsavedBadge && <span className="generalPanel__sectionBadge">Unsaved</span>}</h3><span title="How usable context is measured and when compaction is recommended. Usable capacity is the window minus the handoff reserve and margin.">How usable context is measured and when to compact.</span></div>
    <div className="generalPanel__grid">{FIELDS.map((field) => <div className={`generalPanel__field${draft[field.key] !== saved[field.key] ? ' generalPanel__field--dirty' : ''}`} style={{ gridColumn: 'span 3' }} key={field.key}>
      <label className="generalPanel__label" htmlFor={`general-context-compaction-${field.key}`}>{field.label}<span className="generalPanel__dirty" aria-label={draft[field.key] !== saved[field.key] ? 'Unsaved change' : undefined} /></label>
      <input id={`general-context-compaction-${field.key}`} type="number" className="generalPanel__control" min={field.min} max={field.max} step={field.step} value={draft[field.key]} onChange={(event) => onChange({ ...draft, [field.key]: event.target.value })} disabled={disabled} />
      <span className="generalPanel__help" title={field.detail}>{field.help}</span>
    </div>)}</div>
  </section>;
}
