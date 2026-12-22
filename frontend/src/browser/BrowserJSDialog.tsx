import { useEffect, useId, useRef, useState, type KeyboardEvent, type MutableRefObject, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserJSDialog as JSDialog, BrowserTab } from './browserClient';
import { watchDialogKeys } from './browserJSDialogReceipt';
import { useLastInputZone, type InputZone } from './browserInputZone';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import { SECURE_TEXT_ATTRIBUTE } from './browserSecureText';
import './BrowserJSDialog.css';

export interface BrowserJSDialogProps {
  readonly dialogs: readonly JSDialog[];
  readonly tabs: readonly BrowserTab[];
  readonly activeTabId: string;
  /** Why the operator cannot answer now, in plain words; empty when they can. */
  readonly lockedReason: string;
  readonly closing?: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

const FOCUSABLE = 'button:not(:disabled), input:not(:disabled)';

/** What a secure page's dialog says until its protection from screen capture is proven: nothing the page wrote. */
export const PROTECTION_PENDING_TEXT = "This secure page's message is shown once the page is protected from screen capture.";

/** What the page's own dialog is called to the operator, and the labels of its two answers. */
function wording(dialog: JSDialog): { readonly title: string; readonly ok: string; readonly cancel: string | null } {
  if (dialog.protection_pending === true) {
    return { title: 'A secure page is waiting for an answer', ok: 'OK', cancel: dialog.kind === 'alert' ? null : 'Cancel' };
  }
  const host = dialog.origin === '' ? 'This page' : dialog.origin.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '');
  if (dialog.kind === 'beforeunload') {
    return { title: dialog.reload ? 'Reload this page?' : 'Leave this page?', ok: dialog.reload ? 'Reload' : 'Leave', cancel: 'Stay' };
  }
  return { title: `${host} says`, ok: 'OK', cancel: dialog.kind === 'alert' ? null : 'Cancel' };
}

function beforeUnloadText(dialog: JSDialog): string {
  return dialog.message !== '' ? dialog.message : 'Changes you made may not be saved.';
}

/**
 * The alert, confirm, prompt or beforeunload dialog the active tab's page is
 * blocked in. A modal over the page's stage area (a role="alertdialog", so the
 * shell registers it as an occlusion hole above the native page view): focus is
 * trapped in it, Esc cancels, Enter confirms. It takes focus unless the
 * operator's last input was elsewhere in the shell (the chat beside the stage),
 * so a key meant for the chat never answers the page; it is announced instead.
 * A dialog on another tab waits for that tab: its tab is badged and this
 * announces it, nothing takes the stage.
 */
export function BrowserJSDialog({ dialogs, tabs, activeTabId, lockedReason, closing, onAction }: BrowserJSDialogProps): ReactElement | null {
  const zone = useLastInputZone();
  const [unfocusedId, setUnfocusedId] = useState<string | null>(null);
  const mine = dialogs.find((d) => d.tab_id === activeTabId)
    ?? dialogs.find((d) => (closing && d.kind === 'beforeunload') || !tabs.some((t) => t.id === d.tab_id));
  const elsewhere = dialogs.filter((d) => d.id !== mine?.id);
  const titleOf = (tabId: string): string => tabs.find((t) => t.id === tabId)?.title || 'a background tab';
  const announcement = mine !== undefined && mine.id === unfocusedId ? `The page is waiting on a dialog: ${wording(mine).title}`
    : elsewhere.length === 0 ? '' : `${titleOf(elsewhere[0]!.tab_id)} is waiting on a page dialog. Switch to that tab to answer it.`;
  return <>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{announcement}</span>
    {mine !== undefined && <DialogBox key={`${mine.id}:${mine.protection_pending === true ? 'pending' : 'shown'}`} dialog={mine} lockedReason={lockedReason} zone={zone} onUnfocused={setUnfocusedId} onAction={onAction} />}
  </>;
}

function DialogBox({ dialog, lockedReason, zone, onUnfocused, onAction }: {
  readonly dialog: JSDialog; readonly lockedReason: string; readonly zone: MutableRefObject<InputZone>;
  readonly onUnfocused: (dialogId: string) => void; readonly onAction: BrowserJSDialogProps['onAction'];
}): ReactElement {
  const ref = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const okRef = useRef<HTMLButtonElement>(null);
  const ownsFocus = useRef(false);
  const [text, setText] = useState(dialog.default_text);
  const [sent, setSent] = useState(false);
  const titleId = useId(), bodyId = useId();
  const words = wording(dialog);
  // Not answerable until the operator can read what is being asked.
  const pending = dialog.protection_pending === true;
  const locked = lockedReason !== '' || sent || pending;
  useEffect(() => {
    const lastInput = zone.current;
    const take = lastInput !== 'shell' || !document.hasFocus();
    const previous = take && document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (!take) onUnfocused(dialog.id);
    else if (dialog.kind === 'prompt' && inputRef.current !== null) { inputRef.current.focus(); inputRef.current.select(); } else okRef.current?.focus();
    const stop = watchDialogKeys(dialog.id, dialog.kind, (node) => node !== null && ref.current?.contains(node) === true, { last_input: lastInput, took_focus: take });
    const node = ref.current;
    return () => {
      stop();
      // Stay/Leave may settle after the operator has moved to another shell
      // control. Only return focus still owned by this particular dialog.
      const active = document.activeElement;
      if (ownsFocus.current && document.hasFocus() && previous?.isConnected
        && (active === document.body || (active !== null && node?.contains(active)))) previous.focus();
    };
  }, [dialog.id, dialog.kind]);
  const answer = (accept: boolean): void => {
    if (locked) return;
    setSent(true);
    window.setTimeout(() => setSent(false), 2000); // a rejected reply leaves the dialog up: allow another try
    if (accept) onAction('js_dialog_accept', undefined, { request_id: dialog.id, ...(dialog.kind === 'prompt' ? { text } : {}) });
    else onAction('js_dialog_dismiss', undefined, { request_id: dialog.id });
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    // Typing a prompt answer through an input method: its Enter or Esc accepts or cancels the text, not the dialog.
    if (inputMethodOwnsKey(event, 'js_dialog', 'browser')) return;
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); answer(false); return; }
    if (event.key === 'Enter' && !(event.target instanceof HTMLButtonElement)) { event.preventDefault(); answer(true); return; }
    if (event.key !== 'Tab' || ref.current === null) return;
    const items = Array.from(ref.current.querySelectorAll<HTMLElement>(FOCUSABLE));
    if (items.length === 0) { event.preventDefault(); return; }
    const first = items[0]!, last = items[items.length - 1]!;
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  };
  const message = pending ? PROTECTION_PENDING_TEXT : dialog.kind === 'beforeunload' ? beforeUnloadText(dialog) : dialog.message;
  return <div ref={ref} className="browser-js-dialog" role="alertdialog" aria-labelledby={titleId} aria-describedby={bodyId}
    onFocusCapture={() => { ownsFocus.current = true; }}
    onBlurCapture={(event) => { if (event.relatedTarget instanceof Node && !event.currentTarget.contains(event.relatedTarget)) ownsFocus.current = false; }}
    data-kind={dialog.kind} {...(dialog.secure === true && !pending ? { [SECURE_TEXT_ATTRIBUTE]: '' } : {})} data-browser-overlay="js-dialog" data-browser-overlay-rect="js-dialog" onKeyDown={onKeyDown}>
    <h2 id={titleId} className="browser-js-dialog__title">{words.title}</h2>
    <p id={bodyId} className="browser-js-dialog__message">{message}</p>
    {dialog.truncated && <p className="browser-js-dialog__note">The page sent more text than is shown.</p>}
    {dialog.kind === 'prompt' && !pending && <input ref={inputRef} className="browser-js-dialog__input" type="text" aria-label="Your answer" value={text} disabled={locked} onChange={(event) => setText(event.target.value)} />}
    {lockedReason !== '' && <p className="browser-js-dialog__note">{lockedReason}</p>}
    <div className="browser-js-dialog__actions">
      {words.cancel !== null && <button type="button" disabled={locked} onClick={() => answer(false)}>{words.cancel}</button>}
      <button ref={okRef} type="button" className="browser-js-dialog__ok" disabled={locked} onClick={() => answer(true)}>{words.ok}</button>
    </div>
  </div>;
}

export default BrowserJSDialog;
