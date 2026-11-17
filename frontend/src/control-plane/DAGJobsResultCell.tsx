import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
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
  // A result whose text could not be read shows the cell's dash, like one with no text; the cause goes to the log once.
  const readError = read.phase === 'error' ? read.error ?? 'unreadable' : '';
  useEffect(() => {
    if (readError) reportActiveUIEvent({ level: 'warn', event: 'jobs.result_preview.read_failed', surface: 'jobs', cause: readError, fields: { result_id: target.result.result_id } });
  }, [readError, target.result.result_id]);
  return <td ref={cell} data-context-menu-message-id={target.result.result_id}
    data-context-menu-markdown={line?.markdown ?? ''} data-context-menu-failed="false">
    <div data-context-menu-message-content="">{line?.text ?? (read.phase === 'ready' || read.phase === 'error' ? <span className="dagJobs__muted">—</span> : null)}</div>
  </td>;
}
