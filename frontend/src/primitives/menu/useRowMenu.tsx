import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent as ReactMouseEvent, type ReactElement } from 'react';
import { contentMenuOwns } from './contentMenuPrecedence';
import { RowMenuPopup } from './RowMenuPopup';
import { reportRowMenuChosen, reportRowMenuOpened, type RowMenuOpenedBy } from './rowMenuReport';
import type { RowMenuItem, RowMenuSubject } from './rowMenuTypes';

/** Only one row menu is open at a time: opening one announces itself and every other closes. */
const OPENED_EVENT = 'gormlin:row-menu-opened';

interface OpenState { readonly at: { readonly x: number; readonly y: number }; readonly returnTo: HTMLElement | null; readonly anchor: HTMLElement; readonly toggle: HTMLElement | null; readonly operation: string }

/** A row with nothing to offer right now says nothing about a menu: only the ref is set. */
export interface RowMenuTriggerProps {
  readonly 'aria-haspopup'?: 'menu';
  readonly 'aria-expanded'?: boolean;
  readonly 'aria-controls'?: string;
  readonly 'aria-keyshortcuts'?: string;
  readonly ref: (element: HTMLElement | null) => void;
}

export interface RowMenuController {
  /** Spread on the row's container: right-click anywhere on the row, or Shift+F10 / the context-menu key on any control in it. */
  readonly rowProps: { readonly onContextMenu: (event: ReactMouseEvent<HTMLElement>) => void; readonly onKeyDown: (event: ReactKeyboardEvent<HTMLElement>) => void };
  /** Spread on the row's own focusable control, the one that names the row. */
  readonly triggerProps: RowMenuTriggerProps;
  /** Opens the menu under an element, for a control whose click opens the menu. */
  readonly openFrom: (element: HTMLElement, openedBy: RowMenuOpenedBy) => void;
  /** Closes the menu and returns focus to where it was opened from. */
  readonly close: () => void;
  readonly isOpen: boolean;
  /** The open menu (rendered into the document body), or null. */
  readonly element: ReactElement | null;
}

const isMenuKey = (event: ReactKeyboardEvent): boolean => event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey);

function focusable(element: HTMLElement | null): element is HTMLElement {
  return element !== null && element.isConnected && element.getClientRects().length > 0;
}

/**
 * A row's action menu. The row computes its items from its current state on every render, so the menu always
 * offers what can be done now; an empty list opens nothing and leaves the engine's own menu in place.
 */
export function useRowMenu(subject: RowMenuSubject, items: readonly RowMenuItem[]): RowMenuController {
  const id = `row-menu-${useId().replace(/:/g, '')}`;
  const [open, setOpen] = useState<OpenState | null>(null);
  const trigger = useRef<HTMLElement | null>(null);
  const latest = useRef({ subject, items });
  latest.current = { subject, items };
  const openRef = useRef(open);
  openRef.current = open;

  const close = useCallback((restore: boolean) => {
    const current = openRef.current;
    if (current === null) return;
    openRef.current = null;
    setOpen(null);
    if (!restore) return;
    // Back to the control the menu was opened from, else to the row's own control.
    const target = focusable(current.returnTo) ? current.returnTo : focusable(trigger.current) ? trigger.current : null;
    target?.focus({ preventScroll: true });
  }, []);

  const show = useCallback((at: OpenState['at'], returnTo: HTMLElement | null, anchor: HTMLElement, openedBy: RowMenuOpenedBy, toggle: HTMLElement | null = null): boolean => {
    const { subject: what, items: offered } = latest.current;
    if (offered.length === 0) return false;
    window.dispatchEvent(new CustomEvent(OPENED_EVENT, { detail: id }));
    const next = { at, returnTo, anchor, toggle, operation: reportRowMenuOpened(what, offered, openedBy) };
    openRef.current = next;
    setOpen(next);
    return true;
  }, [id]);

  useEffect(() => {
    if (open === null) return undefined;
    const other = (event: Event) => { if ((event as CustomEvent<string>).detail !== id) close(false); };
    window.addEventListener(OPENED_EVENT, other);
    return () => window.removeEventListener(OPENED_EVENT, other);
  }, [close, id, open]);
  useEffect(() => { if (open !== null && items.length === 0) close(false); }, [close, items.length, open]);

  const inMenu = (target: EventTarget | null) => target instanceof Node && document.getElementById(id)?.contains(target) === true;
  const taken = (event: ReactMouseEvent | ReactKeyboardEvent) => event.isDefaultPrevented() || event.nativeEvent.defaultPrevented;
  const onContextMenu = (event: ReactMouseEvent<HTMLElement>) => {
    // An inner row's menu, or the menu itself, already took this click.
    if (taken(event) || inMenu(event.target)) return;
    if (contentMenuOwns(event.target) || latest.current.items.length === 0) return;
    event.preventDefault();
    const active = document.activeElement instanceof HTMLElement && event.currentTarget.contains(document.activeElement) ? document.activeElement : null;
    show({ x: event.clientX, y: event.clientY }, active, event.currentTarget, 'pointer');
  };
  const onKeyDown = (event: ReactKeyboardEvent<HTMLElement>) => {
    if (taken(event) || !isMenuKey(event) || inMenu(event.target)) return;
    if (contentMenuOwns(event.target) || latest.current.items.length === 0) return;
    const from = event.target instanceof HTMLElement ? event.target : event.currentTarget;
    const box = from.getBoundingClientRect();
    if (show({ x: box.left, y: box.bottom }, from, event.currentTarget, 'keyboard')) event.preventDefault();
  };
  const openFrom = (element: HTMLElement, openedBy: RowMenuOpenedBy) => {
    const box = element.getBoundingClientRect();
    show({ x: box.left, y: box.bottom }, element, element, openedBy, element);
  };
  const choose = (item: RowMenuItem) => {
    const current = openRef.current;
    close(true);
    if (current !== null) reportRowMenuChosen(latest.current.subject, current.operation, item);
    item.run();
  };
  const setTrigger = useCallback((element: HTMLElement | null) => { trigger.current = element; }, []);

  return {
    rowProps: { onContextMenu, onKeyDown },
    triggerProps: items.length === 0 ? { ref: setTrigger }
      : { 'aria-haspopup': 'menu', 'aria-expanded': open !== null, ...(open !== null ? { 'aria-controls': id } : {}),
        'aria-keyshortcuts': 'Shift+F10 ContextMenu', ref: setTrigger },
    openFrom,
    close: () => close(true),
    isOpen: open !== null,
    element: open === null ? null : <RowMenuPopup id={id} label={subject.label} items={items} at={open.at} anchor={open.anchor} toggle={open.toggle} onChoose={choose} onClose={close} />,
  };
}
