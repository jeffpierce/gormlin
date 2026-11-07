import type { CompatDialectView } from '../bridge/generated/providers.gen';
import { DIALECT_FIELD_WORDS, dialectCell } from './compatHostWords';

/** The six dialect fields. Unknown reads as a plain assumption; a changed value shows what it was before. */
export function CompatDialectTable({ dialect, caption }: { readonly dialect: readonly CompatDialectView[]; readonly caption: string }) {
  return <table className="compatHost__dialect">
    <caption>{caption}</caption>
    <thead><tr><th scope="col">Field</th><th scope="col">State</th><th scope="col">Value</th><th scope="col">Was</th></tr></thead>
    <tbody>{dialect.map((row) => {
      const cell = dialectCell(row);
      const changed = row.previous !== undefined && row.previous !== '' && row.previous !== `${row.state}:${row.value ?? ''}`;
      const disagrees = changed && row.previous!.startsWith('declared') && row.state === 'observed';
      return <tr key={row.name} className={changed ? 'compatHost__changed' : undefined}>
        <th scope="row">{DIALECT_FIELD_WORDS[row.name]}</th>
        <td>{cell.state}</td>
        <td>{cell.value || 'none'}</td>
        <td>{row.previous ? <>{row.previous}{changed ? <span> (changed{disagrees ? ': the host disagrees with the declared value' : ''})</span> : null}</> : 'none recorded'}</td>
      </tr>;
    })}</tbody>
  </table>;
}
