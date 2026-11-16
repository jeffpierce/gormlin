import { useEffect, useId, useMemo, useState } from 'react';
import type { ReviewFile, ReviewFileDiff } from '../bridge/generated/review.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { ReviewDiffRows } from './ReviewDiffRows';
import { initialReviewDiffWindow, nextReviewDiffWindow, reviewDiffMoreLabel, type ReviewDiffWindow } from './reviewDiffWindow';

interface Props {
  readonly file: ReviewFile & { readonly location_id?: string }; readonly diff?: ReviewFileDiff; readonly index: number; readonly total: number;
  readonly elementRef: (element: HTMLElement | null) => void; readonly compact?: boolean;
}

const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`;

/** One file of the change: a header, a screen-reader summary, and its unified diff rows. */
export function ReviewDiffFile({ file, diff, index, total, elementRef, compact = false }: Props) {
  // What is shown belongs to the diff it was opened on; a new or reloaded diff starts from its own first window.
  const [opened, setOpened] = useState<{ readonly source: ReviewFileDiff; readonly window: ReviewDiffWindow }>();
  const summaryId = useId();
  const rows = diff?.lines.length ?? 0;
  const shownWindow: ReviewDiffWindow = diff === undefined ? { shown: 0 } : opened?.source === diff ? opened.window : initialReviewDiffWindow(diff.lines, compact);
  const lines = useMemo(() => diff === undefined ? [] : shownWindow.shown < diff.lines.length ? diff.lines.slice(0, shownWindow.shown) : diff.lines, [diff, shownWindow.shown]);
  const surface = compact ? 'chat' : 'board';
  const identity = { path: file.path, ...(file.location_id === undefined ? {} : { location_id: file.location_id }) };
  useEffect(() => {
    if (shownWindow.cause === undefined) return;
    reportActiveUIEvent({ level: 'debug', event: 'review.diff.rows_held', surface, cause: shownWindow.cause,
      fields: { ...identity, rows, shown: shownWindow.shown, remaining: rows - shownWindow.shown } });
  }, [file.path, file.location_id, rows, shownWindow.shown, shownWindow.cause, surface]);
  const showMore = () => {
    if (diff === undefined) return;
    const next = nextReviewDiffWindow(shownWindow.shown, rows);
    reportActiveUIEvent({ level: 'debug', event: 'review.diff.rows_shown', surface, cause: 'requested',
      fields: { ...identity, rows, previous: shownWindow.shown, shown: next.shown } });
    setOpened({ source: diff, window: next });
  };
  const slash = file.path.lastIndexOf('/');
  const summary = `${file.path}, file ${index + 1} of ${total}, ${file.disposition}: ${plural(file.added, 'line')} added, ${plural(file.removed, 'line')} removed.`;
  return <section className="reviewFile" ref={elementRef} aria-label={file.path} aria-describedby={summaryId}>
    <header className="reviewFile__header"><svg width="13" height="13" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M4.2 2.6h6l3.6 3.6v9.2H4.2zM10 2.6v3.8h3.8" /></svg>
      <span className="reviewFile__directory">{file.path.slice(0, slash + 1)}</span><strong>{file.path.slice(slash + 1)}</strong><span className="reviewFile__position">{index + 1} of {total}</span></header>
    <p id={summaryId} className="reviewFile__summary">{summary}</p>
    {!diff ? <p className="reviewFile__note">Loading retained diff…</p> : diff.binary ? <p className="reviewFile__note">Binary file · {file.disposition}. Exact bytes are retained in this change.</p>
      : diff.lines.length === 0 ? <p className="reviewFile__note">{file.disposition === 'unchanged' ? 'No changes.' : file.disposition === 'added' ? 'Empty file added.' : file.disposition === 'deleted' ? 'Empty file deleted.' : `File mode changed: ${file.before_mode} → ${file.after_mode}.`}</p>
      : <>
        <ReviewDiffRows path={file.path} lines={lines} />
        {shownWindow.shown < rows && <button type="button" className="reviewFile__more" onClick={showMore}>{reviewDiffMoreLabel(shownWindow.shown, rows)}</button>}
      </>}
  </section>;
}
