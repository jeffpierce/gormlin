import { useEffect, useRef, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { permissionLabel, type BrowserPageRulePayload, type BrowserPagePermissionPayload, type BrowserPopupPayload } from './browserPageAccessState';
import './BrowserPageAccess.css';

export interface BrowserPageAccessProps {
  readonly prompts: readonly BrowserPagePermissionPayload[];
  readonly popups: readonly BrowserPopupPayload[];
  readonly rules: readonly BrowserPageRulePayload[];
  readonly activeTabId: string;
  readonly disabled: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

function hostOf(origin: string): string {
  try { return new URL(origin).host; } catch { return origin; }
}

function wants(p: BrowserPagePermissionPayload): string {
  const labels = p.permissions.map(permissionLabel);
  return labels.length > 1 ? `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}` : labels[0] ?? 'use a browser feature';
}

/** Permission prompts for the active tab, its open popups, and the saved decisions. Nothing renders when all are empty. */
export function BrowserPageAccess({ prompts, popups, rules, activeTabId, disabled, onAction }: BrowserPageAccessProps): ReactElement | null {
  const mine = prompts.filter((p) => p.tab_id === activeTabId);
  const elsewhere = prompts.length - mine.length;
  const myPopups = popups.filter((p) => p.opener_tab_id === activeTabId);
  const firstRef = useRef<HTMLButtonElement>(null);
  const firstId = mine[0]?.id;
  useEffect(() => { if (firstId !== undefined) firstRef.current?.focus(); }, [firstId]);
  if (mine.length === 0 && elsewhere === 0 && myPopups.length === 0) return null;
  const decide = (action: BrowserControlAction, id: string): void => onAction(action, undefined, { request_id: id });
  return <div className="browser-page-access" data-browser-overlay="page-access" data-browser-overlay-rect="page-access">
    {mine.map((p, index) => <section key={p.id} className="browser-page-access__prompt" role="alertdialog" aria-label={`${hostOf(p.origin)} permission request`}>
      <p><strong>{hostOf(p.origin)}</strong> wants to {wants(p)}.</p>
      <div className="browser-page-access__actions">
        <button ref={index === 0 ? firstRef : undefined} type="button" disabled={disabled} onClick={() => decide('page_permission_allow_once', p.id)}>Allow once</button>
        <button type="button" disabled={disabled} onClick={() => decide('page_permission_always', p.id)}>Always allow</button>
        <button type="button" disabled={disabled} onClick={() => decide('page_permission_block', p.id)}>Block</button>
        <button type="button" disabled={disabled} aria-label={`Dismiss ${hostOf(p.origin)} request without saving`} title="Ask again next time" onClick={() => decide('page_permission_dismiss', p.id)}>Not now</button>
      </div>
    </section>)}
    {elsewhere > 0 && <p className="browser-page-access__note" role="status">{elsewhere} permission {elsewhere === 1 ? 'request is' : 'requests are'} waiting in other tabs.</p>}
    {myPopups.length > 0 && <p className="browser-page-access__note" role="status">
      {myPopups.length === 1 ? 'Popup window open' : `${myPopups.length} popup windows open`} from this tab: {myPopups.map((p) => p.title || hostOf(p.url) || p.url).join(', ')}. They close with the tab.</p>}
    {rules.length > 0 && <details className="browser-page-access__rules"><summary>Saved site permissions ({rules.length})</summary>
      <ul>{rules.map((r) => <li key={`${r.origin}|${r.permission}`}>
        <span>{hostOf(r.origin)}: {permissionLabel(r.permission)}</span><b>{r.decision === 'allow' ? 'Allowed' : r.decision === 'block' ? 'Blocked' : 'Unreadable'}</b>
        <button type="button" disabled={disabled} onClick={() => onAction('page_permission_forget', undefined, { origin: r.origin, permission: r.permission })}>Forget</button>
      </li>)}</ul></details>}
  </div>;
}

export default BrowserPageAccess;
