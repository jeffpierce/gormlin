import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { downloadStatus } from './browserDownloadsState';
import type { BrowserDownload } from './browserClient';
import { chordAria, chordText } from './browserChord';
import './BrowserPanels.css';

export interface BrowserDownloadsProps {
  readonly downloads: readonly BrowserDownload[];
  readonly open: boolean;
  readonly disabled: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

function DownloadIcon(): ReactElement {
  return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2v8M4.5 7 8 10.5 11.5 7M3 13.5h10" /></svg>;
}

/** Toolbar button (Ctrl+J, Cmd+J on macOS) and the panel listing downloads started in this run. */
export function BrowserDownloads({ downloads, open, disabled, onOpenChange, onAction }: BrowserDownloadsProps): ReactElement {
  const panelRef = useRef<HTMLElement>(null);
  const running = downloads.filter((d) => d.state === 'in_progress' || d.state === 'awaiting_save_as').length;
  const finished = downloads.length - running;
  const pausedBefore = useRef(new Map<number, boolean>());
  const [announcement, setAnnouncement] = useState('');
  useEffect(() => {
    // Pause and resume are state changes the operator must be told about, even
    // with the panel closed; byte progress is not announced.
    for (const d of downloads) {
      const was = pausedBefore.current.get(d.id);
      if (was !== undefined && was !== d.paused && d.state === 'in_progress') setAnnouncement(`${d.name || 'Download'} ${d.paused ? 'paused' : 'resumed'}.`);
    }
    pausedBefore.current = new Map(downloads.map((d) => [d.id, d.paused]));
  }, [downloads]);
  useEffect(() => { if (open) panelRef.current?.querySelector<HTMLElement>('button')?.focus(); }, [open]);
  const act = (action: BrowserControlAction, id: number): void => onAction(action, undefined, { download_id: id });
  return <span className="browser-downloads">
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{announcement}</span>
    <button type="button" data-browser-panel="downloads-toggle" className="browser-chrome__icon-button target-size" aria-label={running > 0 ? `Downloads, ${running} running` : 'Downloads'}
      aria-expanded={open} aria-keyshortcuts={chordAria('J')} title={`Downloads (${chordText('J')})`} onClick={() => onOpenChange(!open)}>
      <DownloadIcon />{running > 0 && <span className="browser-downloads__badge" aria-hidden="true">{running}</span>}
    </button>
    {open && <section ref={panelRef} className="browser-downloads__panel" aria-label="Downloads" data-browser-panel="downloads" data-browser-overlay="downloads" data-browser-overlay-rect="downloads"
      onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); onOpenChange(false); } }}>
      <header><strong>DOWNLOADS</strong>
        <button type="button" disabled={disabled || finished === 0} onClick={() => onAction('download_clear')}>Clear finished</button>
        <button type="button" aria-label="Close downloads" onClick={() => onOpenChange(false)}>Close</button></header>
      {downloads.length === 0 ? <p className="browser-downloads__empty">No downloads yet this run.</p> : <ul>
        {downloads.map((d) => <li key={d.id} data-state={d.state}>
          <span className="browser-downloads__name" title={d.path || d.name}>{d.name || 'Download'}</span>
          <span className="browser-downloads__status">{downloadStatus(d)}</span>
          {d.state === 'in_progress' && d.total_bytes > 0 && <progress max={d.total_bytes} value={d.received_bytes} aria-label={`${d.name} progress`} />}
          <span className="browser-downloads__actions">
            {d.state === 'complete' && <button type="button" disabled={disabled} onClick={() => act('download_open', d.id)}>Open</button>}
            {d.state === 'complete' && <button type="button" disabled={disabled} onClick={() => act('download_show', d.id)}>Show in folder</button>}
            {d.state === 'in_progress' && <button type="button" disabled={disabled || !d.cancellable} title={d.cancellable ? undefined : 'This download cannot be paused from here'} onClick={() => act(d.paused ? 'download_resume' : 'download_pause', d.id)}>{d.paused ? 'Resume' : 'Pause'}</button>}
            {d.state === 'in_progress' && <button type="button" disabled={disabled || !d.cancellable} title={d.cancellable ? undefined : 'This download cannot be cancelled from here'} onClick={() => act('download_cancel', d.id)}>Cancel</button>}
          </span>
        </li>)}
      </ul>}
      <p className="browser-downloads__note">Lists all unfinished downloads and the most recent 100 finished downloads since Gormlin launched. Chromium keeps its own download records, which Gormlin cannot read, so earlier downloads are not shown.</p>
    </section>}
  </span>;
}

export default BrowserDownloads;
