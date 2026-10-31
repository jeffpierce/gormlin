import { useEffect, useRef, useState, type RefObject } from 'react';
import type { ReviewFile, ReviewFileDiff } from '../bridge/reviewWire';

interface Props {
  readonly file: ReviewFile; readonly diff?: ReviewFileDiff; readonly index: number; readonly total: number;
  readonly scroll: RefObject<HTMLDivElement>; readonly elementRef: (element: HTMLElement | null) => void; readonly compact?: boolean;
}

/** Keep a continuous file layout while bounding DOM work for large changes. */
export function ReviewDiffFile({ file, diff, index, total, scroll, elementRef, compact = false }: Props) {
  const body = useRef<HTMLDivElement>(null);
  const [window, setWindow] = useState({ start: 0, end: 100, line: 21.875 });
  const [expanded, setExpanded] = useState(false);
  const compactLimit = Math.min(12, diff?.lines.length ?? 0);
  const collapsed = compact && !expanded;
  useEffect(() => {
    const container = scroll.current, element = body.current;
    if (!container || !element || !diff) return;
    let frame = 0;
    const measure = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        const line = parseFloat(getComputedStyle(element).lineHeight) || 21.875;
        if (collapsed) {
          setWindow((previous) => previous.start === 0 && previous.end === compactLimit && previous.line === line ? previous : { start: 0, end: compactLimit, line });
          return;
        }
        const top = container.getBoundingClientRect().top - element.getBoundingClientRect().top;
        const start = Math.min(diff.lines.length, Math.max(0, Math.floor(top / line) - 30));
        const end = Math.min(diff.lines.length, Math.max(start, Math.ceil((top + container.clientHeight) / line) + 30));
        setWindow((previous) => previous.start === start && previous.end === end && previous.line === line ? previous : { start, end, line });
      });
    };
    container.addEventListener('scroll', measure, { passive: true });
    const observer = new ResizeObserver(measure); observer.observe(container); observer.observe(element);
    measure();
    return () => { cancelAnimationFrame(frame); observer.disconnect(); container.removeEventListener('scroll', measure); };
  }, [compact, compactLimit, collapsed, diff, expanded, scroll]);
  useEffect(() => { setExpanded(false); }, [file.path, diff]);
  const slash = file.path.lastIndexOf('/');
  const visibleLines = diff?.lines;
  const showRemaining = Boolean(diff && collapsed && diff.lines.length > compactLimit);
  return <section className="reviewFile" ref={elementRef} aria-label={file.path}>
    <header className="reviewFile__header"><svg width="13" height="13" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M4.2 2.6h6l3.6 3.6v9.2H4.2zM10 2.6v3.8h3.8" /></svg>
      <span className="reviewFile__directory">{file.path.slice(0, slash + 1)}</span><strong>{file.path.slice(slash + 1)}</strong><span className="reviewFile__position">{index + 1} of {total}</span></header>
    {!diff ? <p className="reviewFile__note">Loading retained diff…</p> : diff.binary ? <p className="reviewFile__note">Binary file · {file.disposition}. Exact bytes are retained in this change.</p> : <div ref={body} className="reviewFile__lines" role="list" aria-label={`Diff lines for ${file.path}`}>
      <div aria-hidden="true" style={{ height: collapsed ? 0 : window.start * window.line }} />
      {visibleLines?.slice(collapsed ? 0 : window.start, collapsed ? compactLimit : window.end).map((line, index) => <div key={(collapsed ? 0 : window.start) + index} className={`reviewLine reviewLine--${line.kind}`} role="listitem" aria-posinset={(collapsed ? 0 : window.start) + index + 1} aria-setsize={diff.lines.length}>
        <span className="reviewLine__old" aria-label={line.old_line === undefined ? undefined : `Old line ${line.old_line}`}>{line.old_line}</span>
        <span className="reviewLine__new" aria-label={line.new_line === undefined ? undefined : `New line ${line.new_line}`}>{line.new_line}<span className="reviewLine__singleRemoved">{line.kind === 'removed' ? line.old_line : undefined}</span></span>
        <span className="reviewLine__sign" aria-label={line.kind === 'added' ? 'Added' : line.kind === 'removed' ? 'Removed' : undefined}>{line.kind === 'added' ? '+' : line.kind === 'removed' ? '−' : ' '}</span>
        <span className="reviewLine__text">{line.text || ' '}</span>
      </div>)}
      {showRemaining && <button type="button" className="reviewFile__more" onClick={() => setExpanded(true)}>Show the remaining {diff.lines.length - compactLimit} lines</button>}
      {!showRemaining && !collapsed && <div aria-hidden="true" style={{ height: Math.max(0, diff.lines.length - window.end) * window.line }} />}
      {diff.lines.length === 0 && <p className="reviewFile__note">{file.disposition === 'unchanged' ? 'No changes.' : file.disposition === 'added' ? 'Empty file added.' : file.disposition === 'deleted' ? 'Empty file deleted.' : `File mode changed: ${file.before_mode} → ${file.after_mode}.`}</p>}
    </div>}
  </section>;
}
