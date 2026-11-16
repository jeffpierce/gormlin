import { memo, useMemo } from 'react';
import type { ReviewDiffLine } from '../bridge/generated/review.gen';
import { reviewDiffRows, type ReviewDiffRow } from './reviewDiffRowModel';
import '../primitives/system-modes/system-modes.css';
import './review-diff.css';

/** Forced-colours windows draw the add/remove edge from the shared system-mode rule keyed on this attribute. */
const systemDiff = (kind: ReviewDiffRow['kind']) => kind === 'added' || kind === 'removed' ? kind : undefined;

function Row({ row }: { readonly row: ReviewDiffRow }) {
  return <div className={`reviewDiff__row reviewDiff__row--${row.kind}`}>
    <span className="reviewDiff__lead" data-gormlin-diff={systemDiff(row.kind)}>
      <span className="reviewDiff__number reviewDiff__number--old" aria-hidden="true">{row.oldNumber}</span>
      <span className="reviewDiff__number reviewDiff__number--new" aria-hidden="true">{row.newNumber}</span>
      <span className="reviewDiff__sign" aria-hidden="true">{row.sign}</span>
      <span className="sr-only">{`${row.label}: `}</span>
    </span>
    <span className="reviewDiff__text">{row.marker && <span aria-hidden="true">{row.marker}</span>}{row.text}</span>
  </div>;
}

/**
 * Plain unified diff rows for one file. Long lines scroll sideways inside this
 * group, never the pane; the group takes focus so arrow and page keys scroll it.
 */
export const ReviewDiffRows = memo(function ReviewDiffRows({ path, lines }: { readonly path: string; readonly lines: readonly ReviewDiffLine[] }) {
  const rows = useMemo(() => reviewDiffRows(lines), [lines]);
  return <div className="reviewDiff" role="group" tabIndex={0} aria-label={`Lines of ${path}`}>
    <div className="reviewDiff__rows">{rows.map((row, index) => <Row key={index} row={row} />)}</div>
  </div>;
});
