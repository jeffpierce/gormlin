export interface DAGReplayCapacityDraft {
  readonly totalMiB: string;
  readonly records: string;
  readonly perRunMiB: string;
}

export function DAGReplayCapacityFields({ draft, saved, disabled, onChange }: {
  readonly draft: DAGReplayCapacityDraft;
  readonly saved: DAGReplayCapacityDraft;
  readonly disabled: boolean;
  readonly onChange: (next: DAGReplayCapacityDraft) => void;
}) {
  const fields = [
    { key: 'totalMiB', label: 'Total space (MiB)', max: 65536 },
    { key: 'records', label: 'Action records', max: 1000000 },
    { key: 'perRunMiB', label: 'Space per run (MiB)', max: 256 },
  ] as const;
  const changed = fields.some(({ key }) => draft[key] !== saved[key]);
  return <section className="generalPanel__section" aria-labelledby="dag-replay-capacity-heading">
    <div className="generalPanel__sectionHead"><h3 id="dag-replay-capacity-heading">DAG action history{changed && <span className="generalPanel__sectionBadge">Unsaved</span>}</h3><span>Space reserved for recognizing retries of DAG actions.</span></div>
    <p id="dag-replay-capacity-help">Saved action records are never removed automatically. If a limit is below current use, new actions wait until capacity is increased. Deleting a run retains its action records, which can include its original instructions.</p>
    <div className="generalPanel__grid">{fields.map(({ key, label, max }) => <div className={`generalPanel__field${draft[key] !== saved[key] ? ' generalPanel__field--dirty' : ''}`} style={{ gridColumn: 'span 2' }} key={key}>
      <label className="generalPanel__label" htmlFor={`dag-replay-${key}`}>{label}{draft[key] !== saved[key] && <span className="generalPanel__dirty" aria-label="Unsaved change" />}</label>
      <input id={`dag-replay-${key}`} className="generalPanel__control" type="number" min={key === 'records' ? 1 : 1 / (1024 * 1024)} max={max} step={key === 'records' ? 1 : 'any'} aria-describedby="dag-replay-capacity-help" value={draft[key]} disabled={disabled} onChange={(event) => onChange({ ...draft, [key]: event.target.value })} />
    </div>)}</div>
  </section>;
}

export function dagReplayCapacityError(draft: DAGReplayCapacityDraft): string | null {
  for (const [value, maximum, label, multiplier] of [[draft.totalMiB, 65536, 'Total space', 1024 * 1024], [draft.records, 1000000, 'Action records', 1], [draft.perRunMiB, 256, 'Space per run', 1024 * 1024]] as const) {
    const n = Number(value);
    if (value.trim() === '' || !Number.isSafeInteger(n * multiplier) || n * multiplier < 1 || n > maximum) return `${label} must be positive, no more than ${maximum}, and represent a whole ${multiplier === 1 ? 'record' : 'byte'}.`;
  }
  return null;
}
