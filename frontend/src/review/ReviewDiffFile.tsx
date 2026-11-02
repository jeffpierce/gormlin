import { useEffect, useId, useMemo, useState } from 'react';
import type { ReviewFile, ReviewFileDiff } from '../bridge/generated/review.gen';
import { MonacoDiff } from './monaco/MonacoDiff';

interface Props {
  readonly file: ReviewFile; readonly diff?: ReviewFileDiff; readonly index: number; readonly total: number;
  readonly elementRef: (element: HTMLElement | null) => void; readonly compact?: boolean;
}

const COMPACT_LINES = 12;
const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`;

/** One file of the change: a header, a screen-reader summary, and a read-only Monaco diff. */
export function ReviewDiffFile({ file, diff, index, total, elementRef, compact = false }: Props) {
  const [expanded, setExpanded] = useState(false);
  const summaryId = useId();
  useEffect(() => { setExpanded(false); }, [file.path, diff]);
  const slash = file.path.lastIndexOf('/');
  const collapsed = compact && !expanded;
  const hidden = diff && collapsed ? Math.max(0, diff.lines.length - COMPACT_LINES) : 0;
  const lines = useMemo(() => diff ? (hidden > 0 ? diff.lines.slice(0, COMPACT_LINES) : diff.lines) : [], [diff, hidden]);
  const summary = `${file.path}, file ${index + 1} of ${total}, ${file.disposition}: ${plural(file.added, 'line')} added, ${plural(file.removed, 'line')} removed.`;
  return <section className="reviewFile" ref={elementRef} aria-label={file.path} aria-describedby={summaryId}>
    <header className="reviewFile__header"><svg width="13" height="13" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M4.2 2.6h6l3.6 3.6v9.2H4.2zM10 2.6v3.8h3.8" /></svg>
      <span className="reviewFile__directory">{file.path.slice(0, slash + 1)}</span><strong>{file.path.slice(slash + 1)}</strong><span className="reviewFile__position">{index + 1} of {total}</span></header>
    <p id={summaryId} className="reviewFile__summary">{summary}</p>
    {!diff ? <p className="reviewFile__note">Loading retained diff…</p> : diff.binary ? <p className="reviewFile__note">Binary file · {file.disposition}. Exact bytes are retained in this change.</p>
      : diff.lines.length === 0 ? <p className="reviewFile__note">{file.disposition === 'unchanged' ? 'No changes.' : file.disposition === 'added' ? 'Empty file added.' : file.disposition === 'deleted' ? 'Empty file deleted.' : `File mode changed: ${file.before_mode} → ${file.after_mode}.`}</p>
      : <>
        <MonacoDiff path={file.path} lines={lines} label={`Diff of ${file.path}. Press Tab to leave the editor.`} />
        {hidden > 0 && <button type="button" className="reviewFile__more" onClick={() => setExpanded(true)}>Show the remaining {hidden} lines</button>}
      </>}
  </section>;
}
