import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState, type ReactElement } from 'react';
import { StatusIndicator } from '../primitives/status-indicator';
import { Toggle } from '../primitives/form';
import { stateFor } from '../state-vocab';
import type { BrowserExtension } from './browserExtensionsClient';
import type { BrowserExtensionState } from '../bridge/generated/browserExtensions.gen';
import { useBrowserExtensions } from './useBrowserExtensions';
import './BrowserExtensions.css';

/** Chrome's word for the extension, shown in the shared state vocabulary. */
function indicatorFor(state: BrowserExtensionState) {
  switch (state) {
    case 'enabled': return stateFor('healthy');
    case 'disabled': return stateFor('holding');
    case 'terminated': return stateFor('failed');
    case 'blocklisted': return stateFor('denied');
  }
}

function PuzzleIcon(): ReactElement {
  return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6 2.5h2.5V4a1 1 0 1 0 2 0V2.5H13V6h-1.5a1 1 0 1 0 0 2H13v5.5H9.5V12a1 1 0 1 0-2 0v1.5H3V9h1.5a1 1 0 1 0 0-2H3V2.5h3Z" /></svg>;
}

function ExtensionRow({ item, busy, anyBusy, confirming, onConfirm, api }: {
  readonly item: BrowserExtension; readonly busy: boolean; readonly anyBusy: boolean; readonly confirming: boolean;
  readonly onConfirm: (id: string | null) => void; readonly api: ReturnType<typeof useBrowserExtensions>;
}): ReactElement {
  return <li data-state={item.state} aria-busy={busy || undefined}>
    <span className="browser-extensions__icon" aria-hidden="true">{item.icon_data_url === '' ? <PuzzleIcon /> : <img src={item.icon_data_url} alt="" />}</span>
    <span className="browser-extensions__identity">
      <span className="browser-extensions__name" title={item.description || item.name}>{item.name}</span>
      <span className="browser-extensions__version">{item.version === '' ? '' : `v${item.version}`}</span>
    </span>
    <StatusIndicator state={indicatorFor(item.state)} />
    <Toggle label="On" aria-label={`${item.name} enabled`} checked={item.state === 'enabled'} disabled={anyBusy || item.state === 'blocklisted'}
      onCheckedChange={(enabled) => api.setEnabled(item.id, enabled)} />
    {item.load_error !== '' && <p className="browser-extensions__error" role="alert">{item.load_error}</p>}
    <span className="browser-extensions__actions">
      {item.has_popup && item.state === 'enabled' && <button type="button" className="target-size" disabled={anyBusy} aria-label={`Open ${item.name}`} onClick={() => api.openPopup(item.id)}>Open</button>}
      {item.has_options && <button type="button" className="target-size" disabled={anyBusy} aria-label={`Options for ${item.name}`} onClick={() => api.openOptions(item.id)}>Options</button>}
      {!confirming && <button type="button" className="target-size" disabled={anyBusy} aria-label={`Remove ${item.name}`} onClick={() => onConfirm(item.id)}>Remove</button>}
      {confirming && <span className="browser-extensions__confirm" role="group" aria-label={`Confirm removing ${item.name}`}>
        <span>Remove {item.name}?</span>
        <button type="button" className="target-size browser-extensions__danger" disabled={anyBusy} onClick={() => { onConfirm(null); api.remove(item.id); }}>Remove it</button>
        <button type="button" className="target-size" onClick={() => onConfirm(null)}>Keep</button>
      </span>}
    </span>
  </li>;
}

export interface BrowserExtensionsProps {
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly onOpenTab: (url: string) => void;
  readonly disabled?: boolean;
}

/** Toolbar button and the panel listing the browser profile's extensions. The browser's panel state owns open. */
export function BrowserExtensions({ open, onOpenChange, onOpenTab, disabled = false }: BrowserExtensionsProps): ReactElement {
  const api = useBrowserExtensions();
  const [confirming, setConfirming] = useState<string | null>(null);
  const panelRef = useRef<HTMLElement>(null);
  const anyBusy = api.busy !== null;
  const { extensions, refresh } = api;
  useEffect(() => { if (open) panelRef.current?.querySelector<HTMLElement>('button')?.focus(); }, [open]);
  // The list is read when the panel opens, never on toolbar mount; a failed list is retried on the next open.
  useEffect(() => { if (open && extensions === null) refresh(); }, [open, extensions, refresh]);
  const close = (): void => { onOpenChange(false); setConfirming(null); };
  const openTab = (url: string): void => { close(); onOpenTab(url); };
  return <span className="browser-extensions">
    <button type="button" data-browser-panel="extensions-toggle" className="browser-chrome__icon-button target-size" aria-label="Extensions" aria-expanded={open} title="Extensions" disabled={disabled} onClick={() => (open ? close() : onOpenChange(true))}>
      <PuzzleIcon />
    </button>
    {open && <section ref={panelRef} className="browser-extensions__panel" aria-label="Extensions" data-browser-panel="extensions" data-browser-overlay="extensions" data-browser-overlay-rect="extensions"
      onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); } }}>
      <header><strong>EXTENSIONS</strong>
        <button type="button" className="target-size" aria-label="Close extensions" onClick={close}>Close</button></header>
      <div className="browser-extensions__actions" role="group" aria-label="Extension controls">
        <button type="button" className="target-size" onClick={() => openTab('https://chromewebstore.google.com/')}>Chrome Web Store</button>
        <button type="button" className="target-size" onClick={() => openTab('chrome://extensions/')}>Manage extensions</button>
        <button type="button" className="target-size" disabled={anyBusy} onClick={api.addFromFolder}>{api.busy === 'install' ? 'Adding…' : 'Add from folder...'}</button>
      </div>
      {api.error !== '' && <p className="browser-extensions__error" role="alert"><CodedMessage text={api.error} /> <button type="button" className="target-size" onClick={api.dismissError}>Dismiss</button></p>}
      {extensions === null ? (api.error === '' ? <p className="browser-extensions__empty" role="status">Reading the browser profile…</p> : null)
        : extensions.length === 0 ? <p className="browser-extensions__empty">No extensions are installed.</p>
          : <ul aria-label="Installed extensions">
            {extensions.map((item) => <ExtensionRow key={item.id} item={item} busy={api.busy === item.id} anyBusy={anyBusy}
              confirming={confirming === item.id} onConfirm={setConfirming} api={api} />)}
          </ul>}
    </section>}
  </span>;
}

export default BrowserExtensions;
