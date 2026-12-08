import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ReviewDiffLine, ReviewFile, ReviewFileDiff } from '../bridge/generated/review.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { failureCode, failureSentence } from '../shell/failureSentence';
import { ReviewDiffRows } from './ReviewDiffRows';
import { initialReviewDiffWindow, nextReviewDiffWindow, REVIEW_DIFF_STALE, reviewDiffMoreLabel, reviewDiffTotal, type ReviewDiffWindow } from './reviewDiffWindow';

/** Reads `limit` more diff rows of this file from row `offset`; the host serves a file's diff a page at a time. */
export type ReviewDiffRowLoader = (offset: number, limit: number) => Promise<readonly ReviewDiffLine[]>;

interface Props {
  readonly file: ReviewFile & { readonly location_id?: string }; readonly diff?: ReviewFileDiff; readonly index: number; readonly total: number;
  readonly elementRef: (element: HTMLElement | null) => void; readonly compact?: boolean; readonly loadRows?: ReviewDiffRowLoader;
  /** Reads the change again; offered when a page belongs to a snapshot the change no longer holds. */
  readonly onReload?: () => void;
}

interface Opened { readonly source: ReviewFileDiff; readonly window: ReviewDiffWindow; readonly loaded: readonly ReviewDiffLine[] }

const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`;
const messageOf = (cause: unknown) => cause instanceof Error ? cause.message
  : typeof cause === 'object' && cause !== null && 'message' in cause ? String(cause.message) : 'The next rows of this diff could not be read.';
const codeOf = (cause: unknown, message: string) => typeof cause === 'object' && cause !== null && 'code' in cause && typeof cause.code === 'string'
  ? cause.code : failureCode(message);

interface Reading { readonly source: ReviewFileDiff; readonly error?: string; readonly stale?: boolean }

/** One file of the change: a header, a screen-reader summary, and its unified diff rows. */
export function ReviewDiffFile({ file, diff, index, total, elementRef, compact = false, loadRows, onReload }: Props) {
  // What is shown belongs to the diff it was opened on; a new or reloaded diff (a refresh of the same digest
  // included) starts from its own first window. A page read for an earlier diff is dropped when it returns.
  const [opened, setOpened] = useState<Opened>();
  const [reading, setReading] = useState<Reading>();
  const live = useRef(diff);
  useLayoutEffect(() => { live.current = diff; }, [diff]);
  const summaryId = useId();
  const current = diff !== undefined && opened?.source === diff ? opened : undefined;
  const loaded = current?.loaded ?? diff?.lines ?? [];
  const rows = diff === undefined ? 0 : reviewDiffTotal(diff);
  const shownWindow: ReviewDiffWindow = diff === undefined ? { shown: 0 } : current ? current.window : initialReviewDiffWindow(diff.lines, compact, rows);
  const lines = useMemo(() => shownWindow.shown < loaded.length ? loaded.slice(0, shownWindow.shown) : loaded, [loaded, shownWindow.shown]);
  const busy = diff !== undefined && reading?.source === diff && reading.error === undefined;
  const failed = diff !== undefined && reading?.source === diff ? reading.error : undefined;
  const stale = failed !== undefined && reading?.stale === true;
  const surface = compact ? 'chat' : 'board';
  const identity = { path: file.path, ...(file.location_id === undefined ? {} : { location_id: file.location_id }) };
  useEffect(() => {
    if (shownWindow.cause === undefined) return;
    reportActiveUIEvent({ level: 'debug', event: 'review.diff.rows_held', surface, cause: shownWindow.cause,
      fields: { ...identity, rows, shown: shownWindow.shown, remaining: rows - shownWindow.shown } });
  }, [file.path, file.location_id, rows, shownWindow.shown, shownWindow.cause, surface]);
  const showMore = async () => {
    if (diff === undefined || busy || stale) return;
    const source = diff;
    const next = nextReviewDiffWindow(shownWindow.shown, rows);
    let have = loaded;
    if (next.shown > have.length) {
      if (loadRows === undefined) return;
      setReading({ source });
      try {
        const more = await loadRows(have.length, next.shown - have.length);
        if (more.length === 0) throw new Error('The host returned no rows for the next page of this diff.');
        have = [...have, ...more];
      } catch (cause) {
        const error = messageOf(cause);
        const code = codeOf(cause, error);
        reportActiveUIEvent({ level: 'debug', event: 'review.diff.rows_unread', surface, cause: code === REVIEW_DIFF_STALE ? 'snapshot_moved' : 'read_failed',
          fields: { ...identity, rows, offset: have.length, limit: next.shown - have.length, error, ...(code === undefined ? {} : { code }),
            superseded: live.current !== source } });
        if (live.current === source) setReading({ source, error: failureSentence(error), stale: code === REVIEW_DIFF_STALE });
        return;
      }
      // A reply to a request made before a refresh belongs to the diff that was replaced.
      if (live.current !== source) return;
      setReading(undefined);
    }
    const window = next.shown > have.length ? { shown: have.length, cause: 'row_step' as const } : next;
    reportActiveUIEvent({ level: 'debug', event: 'review.diff.rows_shown', surface, cause: 'requested',
      fields: { ...identity, rows, previous: shownWindow.shown, shown: window.shown } });
    setOpened({ source, window, loaded: have });
  };
  const slash = file.path.lastIndexOf('/');
  const summary = `${file.path}, file ${index + 1} of ${total}, ${file.disposition}: ${plural(file.added, 'line')} added, ${plural(file.removed, 'line')} removed.`;
  return <section className="reviewFile" ref={elementRef} aria-label={file.path} aria-describedby={summaryId}>
    <header className="reviewFile__header"><svg width="13" height="13" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M4.2 2.6h6l3.6 3.6v9.2H4.2zM10 2.6v3.8h3.8" /></svg>
      <span className="reviewFile__directory">{file.path.slice(0, slash + 1)}</span><strong>{file.path.slice(slash + 1)}</strong><span className="reviewFile__position">{index + 1} of {total}</span></header>
    <p id={summaryId} className="reviewFile__summary">{summary}</p>
    {!diff ? null : diff.binary ? <p className="reviewFile__note">Binary file · {file.disposition}</p>
      : rows === 0 ? <p className="reviewFile__note">{file.disposition === 'unchanged' ? 'No changes.' : file.disposition === 'added' ? 'Empty file added.' : file.disposition === 'deleted' ? 'Empty file deleted.' : `File mode changed: ${file.before_mode} → ${file.after_mode}.`}</p>
      : <>
        <ReviewDiffRows path={file.path} lines={lines} />
        {failed !== undefined && <p role="alert" className="reviewFile__note">{failed}</p>}
        {stale && onReload !== undefined && <button type="button" className="reviewFile__reload" onClick={onReload}>Reload the change</button>}
        {shownWindow.shown < rows && !stale && <button type="button" className="reviewFile__more" onClick={() => { void showMore(); }} disabled={busy || undefined} aria-busy={busy || undefined}>{busy ? 'Reading the next lines…' : reviewDiffMoreLabel(shownWindow.shown, rows)}</button>}
      </>}
  </section>;
}
