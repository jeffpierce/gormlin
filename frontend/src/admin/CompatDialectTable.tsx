import type { CompatDialectView } from '../bridge/generated/providers.gen';
import { DIALECT_FIELD_WORDS, dialectCell } from './compatHostWords';

/**
 * How a probed field relates to what the record held before ("state:value").
 * Same rule as the host's compatinfo FieldChange.Disagreement: a known earlier
 * value that the probe observed differently. Observing a declared value again
 * confirms it.
 */
function fieldChange(row: CompatDialectView): string | null {
  if (!row.previous || row.previous === `${row.state}:${row.value ?? ''}`) return null;
  const split = row.previous.indexOf(':');
  const state = split < 0 ? row.previous : row.previous.slice(0, split);
  const value = split < 0 ? '' : row.previous.slice(split + 1);
  if (row.state !== 'observed' || (state !== 'declared' && state !== 'observed')) return 'changed';
  if (value === (row.value ?? '')) return state === 'declared' ? 'confirmed by the probe' : 'changed';
  return state === 'declared' ? 'changed: the host disagrees with the declared value' : 'changed: the host answered differently than before';
}

/** The six dialect fields. Unknown reads as a plain assumption; a changed value shows what it was before. */
export function CompatDialectTable({ dialect, caption }: { readonly dialect: readonly CompatDialectView[]; readonly caption: string }) {
  return <table className="compatHost__dialect">
    <caption>{caption}</caption>
    <thead><tr><th scope="col">Field</th><th scope="col">State</th><th scope="col">Value</th><th scope="col">Was</th></tr></thead>
    <tbody>{dialect.map((row) => {
      const cell = dialectCell(row);
      const change = fieldChange(row);
      return <tr key={row.name} className={change !== null && change !== 'confirmed by the probe' ? 'compatHost__changed' : undefined}>
        <th scope="row">{DIALECT_FIELD_WORDS[row.name]}</th>
        <td>{cell.state}</td>
        <td>{cell.value || 'none'}</td>
        <td>{row.previous ? <>{row.previous}{change !== null ? <span> ({change})</span> : null}</> : 'none recorded'}</td>
      </tr>;
    })}</tbody>
  </table>;
}
