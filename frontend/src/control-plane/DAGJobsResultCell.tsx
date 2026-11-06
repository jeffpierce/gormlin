import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ChildResultTextTarget } from './childResultTextReader';
import { firstResultLinePreview } from './childResultTextReader';
import { useChildResultText } from './useChildResultText';

export function DAGJobsResultCell({ client, target, active }: { readonly client: HostClient; readonly target: ChildResultTextTarget; readonly active: boolean }) {
  const cell = useRef<HTMLTableCellElement>(null);
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    if (!active) { setVisible(false); return; }
    if (!cell.current) return;
    if (typeof IntersectionObserver === 'undefined') { setVisible(true); return; }
    const observer = new IntersectionObserver(([entry]) => setVisible(entry.isIntersecting));
    observer.observe(cell.current); return () => observer.disconnect();
  }, [active]);
  const read = useChildResultText(client, target, active && visible);
  const line = read.phase === 'ready' ? firstResultLinePreview(read.previewTexts ?? []) : undefined;
  const absent = read.phase === 'error' ? 'Saved result could not be read; inspect the saved response for its cause.'
    : read.phase === 'ready' ? 'No plain-text result preview' : 'Saved result has not been read yet.';
  return <td ref={cell} data-context-menu-message-id={target.result.result_id}
    data-context-menu-markdown={line?.markdown ?? ''} data-context-menu-failed="false">
    <div data-context-menu-message-content="">{line?.text ?? <span aria-label={absent} title={absent} className="dagJobs__muted">{read.phase === 'error' ? 'unreadable' : read.phase === 'ready' ? 'no preview' : 'reading…'}</span>}</div>
  </td>;
}
