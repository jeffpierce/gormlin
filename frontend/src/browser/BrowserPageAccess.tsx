import { useEffect, useLayoutEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { permissionLabel, permissionOnceNote, securePermissionScopeNote, systemLocationNote } from './browserPageAccessState';
import type { PagePermissionRule, BrowserPagePermission, BrowserPopup } from './browserClient';
import { BrowserSiteRules, hostOf } from './BrowserSiteRules';
import { usePermissionFocusOwnership } from './browserInputZone';
import { SECURE_TEXT_ATTRIBUTE } from './browserSecureText';
import './BrowserPageAccess.css';

export interface BrowserPageAccessProps {
  readonly prompts: readonly BrowserPagePermission[];
  readonly popups: readonly BrowserPopup[];
  readonly rules: readonly PagePermissionRule[];
  readonly rulesOpen: boolean;
  readonly onRulesClose: () => void;
  readonly activeTabId: string;
  readonly disabled: boolean;
  readonly dismissDisabled?: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

function wants(p: BrowserPagePermission): string {
  const labels = p.permissions.map(permissionLabel);
  return labels.length > 1 ? `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}` : labels[0] ?? 'use a browser feature';
}

function permissionOutcomeText(p: BrowserPagePermission): string {
  if (p.recovery_detail === 'Answer sent.' || p.recovery_detail === 'Answer not confirmed. Ask again if you still want it.') return p.recovery_detail;
  return 'Not granted. Ask again if you still want it.';
}

function requestText(p: BrowserPagePermission): string {
  if (p.callback_state && p.callback_state !== 'held') {
    return `${hostOf(p.origin)} ${permissionOutcomeText(p)}`;
  }
  const scope = p.scope === 'secure_session' ? ` ${securePermissionScopeNote}` : '';
  const appScheme = p.permissions[0]?.slice('open_app_'.length) ?? 'application';
  return `${hostOf(p.origin)} wants to ${p.app ? `open ${p.app} for ${appScheme}: links` : wants(p)}.${scope}`;
}

/** Permission prompts, popups and the saved-decisions list. They sit in the chrome's own flow so the page below is pushed down, never covered. */
export function BrowserPageAccess({ prompts, popups, rules, rulesOpen, onRulesClose, activeTabId, disabled, dismissDisabled = disabled, onAction }: BrowserPageAccessProps): ReactElement | null {
  const mine = prompts.filter((p) => p.tab_id === activeTabId || (p.tab_id === '' && p.callback_state && p.callback_state !== 'held'));
  const elsewhere = prompts.length - mine.length;
  const myPopups = popups.filter((p) => p.opener_tab_id === activeTabId);
  const { zone, focusedPromptId } = usePermissionFocusOwnership();
  const firstRef = useRef<HTMLElement | null>(null);
  const regions = useRef(new Map<string, HTMLElement>());
  const actionFocus = useRef<string | null>(null);
  const restoringActionFocus = useRef(false);
  const seenPromptIds = useRef(new Set<string>());
  const announcedPromptIds = useRef<string[]>([]);
  const previousTabId = useRef(activeTabId);
  const previousPromptIds = useRef<readonly string[]>([]);
  const promptReturnFocus = useRef<HTMLElement | null>(null);
  const transferPromptFocus = useRef(false);
  const currentMine = useRef(mine);
  currentMine.current = mine;
  const currentTabId = useRef(activeTabId);
  currentTabId.current = activeTabId;
  const [announcement, setAnnouncement] = useState(() => mine
    .filter((p) => p.callback_state && p.callback_state !== 'held')
    .map(requestText)
    .join(' '));
  const promptIds = mine.map((prompt) => prompt.id);
  const firstId = promptIds[0];
  const promptSignature = JSON.stringify(promptIds);
  useEffect(() => {
    const key = (p: BrowserPagePermission): string => `${p.id}:${p.content_revision}`;
    const currentIds = new Set(prompts.map(key));
    for (const id of seenPromptIds.current) if (!currentIds.has(id)) seenPromptIds.current.delete(id);
    const added = mine.filter((p) => !seenPromptIds.current.has(key(p)));
    for (const prompt of mine) seenPromptIds.current.add(key(prompt));
    if (added.length > 0) {
      announcedPromptIds.current = added.map(key);
      const outcomes = added.filter((p) => p.callback_state && p.callback_state !== 'held');
      if (outcomes.length > 0) setAnnouncement(outcomes.map(requestText).join(' '));
      else {
        const label = added.length === 1 ? 'New permission request' : 'New permission requests';
        setAnnouncement(`${label}: ${added.map(requestText).join(' ')} Use Tab to reach the request; no choice has been made.`);
      }
    } else if (announcedPromptIds.current.some((id) => !mine.some((prompt) => key(prompt) === id))) {
      announcedPromptIds.current = [];
      setAnnouncement('');
    } else if (mine.length === 0) setAnnouncement('');
  }, [activeTabId, prompts, zone]);
  useLayoutEffect(() => {
    const effectPromptIds = JSON.parse(promptSignature) as string[];
    const wasFocusedInActivePrompt = focusedPromptId.current !== null && effectPromptIds.includes(focusedPromptId.current);
    const tabChanged = previousTabId.current !== activeTabId;
    // Arrival never takes focus. Only a deliberately entered request that
    // disappears may transfer its owned focus to another non-granting region.
    const shouldTakeFocus = firstId !== undefined && document.hasFocus() && zone.current === 'browser'
      && !wasFocusedInActivePrompt && transferPromptFocus.current && !tabChanged;
    transferPromptFocus.current = false;
    if (tabChanged) promptReturnFocus.current = null;
    if (firstId === undefined) {
      previousTabId.current = activeTabId;
      previousPromptIds.current = effectPromptIds;
      return;
    }
    const target = firstRef.current;
    if (shouldTakeFocus && target !== null && promptReturnFocus.current === null && document.activeElement instanceof HTMLElement) {
      promptReturnFocus.current = document.activeElement;
    }
    if (shouldTakeFocus) target?.focus();
    previousTabId.current = activeTabId;
    previousPromptIds.current = effectPromptIds;
    return () => {
      const currentIds = currentMine.current.map((prompt) => prompt.id);
      const focusedId = focusedPromptId.current;
      const focusedPromptClosed = focusedId !== null && previousPromptIds.current.includes(focusedId) && !currentIds.includes(focusedId);
      if (currentTabId.current !== activeTabId) { promptReturnFocus.current = null; return; }
      if (zone.current === 'shell' || !document.hasFocus()) {
        if (focusedId === null || !currentIds.includes(focusedId)) promptReturnFocus.current = null;
        return;
      }
      if (focusedPromptClosed) {
        if (currentIds.length > 0) transferPromptFocus.current = true;
        else {
          const previous = promptReturnFocus.current;
          if (previous?.isConnected && previous.getClientRects().length > 0 && !previous.matches(':disabled,[inert],[hidden]')) previous.focus();
          promptReturnFocus.current = null;
        }
      } else if (focusedId === null || !currentIds.includes(focusedId)) promptReturnFocus.current = null;
    };
  }, [activeTabId, firstId, promptSignature, zone]);
  useLayoutEffect(() => {
    const id = actionFocus.current;
    if (!id) return;
    const target = regions.current.get(id);
    if (!target || !mine.some((p) => p.id === id)) { actionFocus.current = null; return; }
    const active = document.activeElement;
    if (document.hasFocus() && zone.current === 'browser' && (active === document.body || !active?.isConnected)) {
      restoringActionFocus.current = true;
      target.focus();
      restoringActionFocus.current = false;
      actionFocus.current = null;
    } else if (active && active !== document.body && !target.contains(active)) {
      // Keep ownership while its control is still present. The response may
      // remove that control later; an intentional move elsewhere relinquishes it.
      actionFocus.current = null;
    }
  }, [prompts, activeTabId, zone]);
  if (mine.length === 0 && elsewhere === 0 && myPopups.length === 0 && !rulesOpen) return null;
  const decide = (action: BrowserControlAction, p: BrowserPagePermission): void => {
    if (regions.current.get(p.id)?.contains(document.activeElement)) actionFocus.current = p.id;
    onAction(action, undefined, { request_id: p.id, request_revision: p.content_revision });
  };
  return <div className="browser-page-access" data-browser-page-access="true">
    <span className="gormlin-visually-hidden" role="status" aria-live="polite" aria-atomic="true">{announcement}</span>
    {mine.map((p, index) => <section key={p.id} ref={(node) => { if (node) regions.current.set(p.id, node); else regions.current.delete(p.id); if (index === 0) firstRef.current = node; }} tabIndex={0} data-page-permission-prompt-id={p.id} {...(p.secure === true ? { [SECURE_TEXT_ATTRIBUTE]: '' } : {})} className="browser-page-access__prompt" role="region" aria-label={requestText(p)} onFocusCapture={(event) => {
      const previous = event.relatedTarget;
      if (!restoringActionFocus.current && previous instanceof HTMLElement && previous.isConnected && !previous.closest('[data-page-permission-prompt-id]')) promptReturnFocus.current = previous;
    }}>
      <p><strong>{hostOf(p.origin)}</strong> {p.callback_state && p.callback_state !== 'held' ? permissionOutcomeText(p) : `wants to ${p.app ? `open ${p.app}` : wants(p)}.`}</p>
      {(!p.callback_state || p.callback_state === 'held') && p.app && <p>{p.permissions.map(permissionLabel).join(', ')}</p>}
      {(!p.callback_state || p.callback_state === 'held') && <p className="browser-page-access__scope">{p.scope === 'secure_session' ? securePermissionScopeNote : p.app ? 'Always open and Never save a choice for this site.' : 'Always allow and Block save a choice for this site.'}</p>}
      {(!p.callback_state || p.callback_state === 'held') && <p className="browser-page-access__scope">{permissionOnceNote(p)}</p>}
      {(!p.callback_state || p.callback_state === 'held') && p.recovery_detail && <p className="browser-page-access__recovery" role="status" aria-live="polite">{p.recovery_detail}</p>}
      {( !p.callback_state || p.callback_state === 'held') && <div className="browser-page-access__actions">
        {(!p.callback_state || p.callback_state === 'held') && p.recovery_state !== 'cancelling' ? <>
          <button type="button" disabled={disabled || p.recovery_state === 'retrying'} onClick={() => decide('page_permission_allow_once', p)}>{p.app ? `Open ${p.app} once` : 'Allow once'}</button>
          <button type="button" disabled={disabled || p.recovery_state === 'retrying'} onClick={() => decide('page_permission_always', p)}>{p.scope === 'secure_session' ? p.app ? 'Open for this secure session' : 'Allow for this secure session' : p.app ? 'Always open' : 'Always allow'}</button>
          <button type="button" disabled={disabled || p.recovery_state === 'retrying'} onClick={() => decide('page_permission_block', p)}>{p.scope === 'secure_session' ? 'Block for this secure session' : p.app ? 'Never' : 'Block'}</button>
          <button type="button" disabled={dismissDisabled || p.recovery_state === 'retrying'} aria-label={`Not now. Dismiss ${hostOf(p.origin)} request without saving`} title="Ask again next time" onClick={() => decide('page_permission_dismiss', p)}>Not now</button>
        </> : <>
          {(p.recovery_state === 'unknown' || p.recovery_state === 'retrying') && <button type="button" disabled={disabled || p.recovery_state === 'retrying'} onClick={() => decide('page_permission_reconcile', p)}>Retry current settings</button>}
          <button type="button" disabled={dismissDisabled || p.recovery_state === 'retrying' || p.recovery_state === 'cancelling' || p.recovery_state === 'releasing'} title="Does not undo an earlier request effect" onClick={() => decide('page_permission_dismiss', p)}>{p.recovery_state === 'applied' || p.recovery_state === 'cancelled' || p.recovery_state === 'superseded' || p.recovery_state === 'releasing' ? 'Finish cleanup' : p.recovery_state === 'cancelling' ? 'Cancelling request' : 'Cancel pending choice'}</button>
        </>}
      </div>}
      {(!p.callback_state || p.callback_state === 'held') && p.system_location && <p className="browser-page-access__system" role="status">{systemLocationNote(p.system_location)}
        {p.system_location_settings && <button type="button" disabled={disabled} onClick={() => onAction('open_location_settings')}>Open location settings</button>}</p>}
    </section>)}
    {elsewhere > 0 && <p className="browser-page-access__note" role="status">{elsewhere} permission {elsewhere === 1 ? 'request is' : 'requests are'} waiting in other tabs.</p>}
    {myPopups.length > 0 && <p className="browser-page-access__note" role="status">
      {myPopups.length === 1 ? 'Popup window open' : `${myPopups.length} popup windows open`} from this tab: {myPopups.map((p) => p.title || hostOf(p.url) || p.url).join(', ')}. They close with the tab.</p>}
    {rulesOpen && <BrowserSiteRules rules={rules} disabled={disabled} onAction={onAction} onClose={onRulesClose} />}
  </div>;
}

export default BrowserPageAccess;
