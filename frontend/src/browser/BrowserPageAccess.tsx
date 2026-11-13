import { useEffect, useRef, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { permissionLabel, systemLocationNote } from './browserPageAccessState';
import type { PagePermissionRule, BrowserPagePermission, BrowserPopup } from './browserClient';
import { BrowserSiteRules, hostOf } from './BrowserSiteRules';
import './BrowserPageAccess.css';

export interface BrowserPageAccessProps {
  readonly prompts: readonly BrowserPagePermission[];
  readonly popups: readonly BrowserPopup[];
  readonly rules: readonly PagePermissionRule[];
  readonly rulesOpen: boolean;
  readonly onRulesClose: () => void;
  readonly activeTabId: string;
  readonly disabled: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

function wants(p: BrowserPagePermission): string {
  const labels = p.permissions.map(permissionLabel);
  return labels.length > 1 ? `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}` : labels[0] ?? 'use a browser feature';
}

/** Permission prompts, popups and the saved-decisions list. They sit in the chrome's own flow so the page below is pushed down, never covered. */
export function BrowserPageAccess({ prompts, popups, rules, rulesOpen, onRulesClose, activeTabId, disabled, onAction }: BrowserPageAccessProps): ReactElement | null {
  const mine = prompts.filter((p) => p.tab_id === activeTabId);
  const elsewhere = prompts.length - mine.length;
  const myPopups = popups.filter((p) => p.opener_tab_id === activeTabId);
  const firstRef = useRef<HTMLButtonElement>(null);
  const firstId = mine[0]?.id;
  useEffect(() => { if (firstId !== undefined) firstRef.current?.focus(); }, [firstId]);
  if (mine.length === 0 && elsewhere === 0 && myPopups.length === 0 && !rulesOpen) return null;
  const decide = (action: BrowserControlAction, id: string): void => onAction(action, undefined, { request_id: id });
  return <div className="browser-page-access" data-browser-page-access="true">
    {mine.map((p, index) => <section key={p.id} className="browser-page-access__prompt" role="alertdialog" aria-label={`${hostOf(p.origin)} permission request`}>
      <p><strong>{hostOf(p.origin)}</strong> wants to {p.app ? `open ${p.app}` : wants(p)}.</p>
      <div className="browser-page-access__actions">
        <button ref={index === 0 ? firstRef : undefined} type="button" disabled={disabled} onClick={() => decide('page_permission_allow_once', p.id)}>{p.app ? `Open ${p.app}` : 'Allow once'}</button>
        <button type="button" disabled={disabled} onClick={() => decide('page_permission_always', p.id)}>{p.app ? 'Always open' : 'Always allow'}</button>
        <button type="button" disabled={disabled} onClick={() => decide('page_permission_block', p.id)}>{p.app ? 'Never' : 'Block'}</button>
        <button type="button" disabled={disabled} aria-label={`Dismiss ${hostOf(p.origin)} request without saving`} title="Ask again next time" onClick={() => decide('page_permission_dismiss', p.id)}>Not now</button>
      </div>
      {p.system_location && <p className="browser-page-access__system" role="status">{systemLocationNote(p.system_location)}
        {p.system_location_settings && <button type="button" disabled={disabled} onClick={() => onAction('open_location_settings')}>Open location settings</button>}</p>}
    </section>)}
    {elsewhere > 0 && <p className="browser-page-access__note" role="status">{elsewhere} permission {elsewhere === 1 ? 'request is' : 'requests are'} waiting in other tabs.</p>}
    {myPopups.length > 0 && <p className="browser-page-access__note" role="status">
      {myPopups.length === 1 ? 'Popup window open' : `${myPopups.length} popup windows open`} from this tab: {myPopups.map((p) => p.title || hostOf(p.url) || p.url).join(', ')}. They close with the tab.</p>}
    {rulesOpen && <BrowserSiteRules rules={rules} disabled={disabled} onAction={onAction} onClose={onRulesClose} />}
  </div>;
}

export default BrowserPageAccess;
