import { Fragment, useEffect, useLayoutEffect, useRef, type KeyboardEvent as ReactKeyboardEvent, type ReactElement, type SyntheticEvent } from 'react';
import { createPortal } from 'react-dom';
import type { RowMenuItem } from './rowMenuTypes';
import '../target-size/target-size.css';
import './rowMenu.css';

/** Space kept between the menu and the window edge. */
const EDGE = 8;

export interface RowMenuPopupProps {
  readonly id: string;
  readonly label: string;
  readonly items: readonly RowMenuItem[];
  /** Pointer position, or the bottom-left corner of the focused row control. */
  readonly at: { readonly x: number; readonly y: number };
  /** The row the menu belongs to: scrolling it away closes the menu; other scrolling (a streaming chat beside it) does not. */
  readonly anchor: HTMLElement | null;
  /** The menu button it was opened from: a press there toggles the menu instead of closing it twice. */
  readonly toggle: HTMLElement | null;
  readonly onChoose: (item: RowMenuItem) => void;
  /** Closes the menu; restore=true returns focus to the row. */
  readonly onClose: (restore: boolean) => void;
}

/** The menu stops its own events here so nothing reaches the row it was opened from (portals bubble to their React parent). */
const isolate = (event: SyntheticEvent) => event.stopPropagation();

/**
 * Puts the menu at a viewport point inside its bounds (the window, or the open dialog it belongs to). A dialog's
 * transform makes it the menu's containing block, so the menu's own origin is measured and taken off.
 */
function place(menu: HTMLElement, at: RowMenuPopupProps['at'], host: HTMLElement): void {
  menu.style.left = '0px'; menu.style.top = '0px';
  const origin = menu.getBoundingClientRect();
  const bounds = host === document.body ? { left: 0, top: 0, right: window.innerWidth, bottom: window.innerHeight } : host.getBoundingClientRect();
  const width = menu.offsetWidth, height = menu.offsetHeight;
  const maxLeft = Math.max(bounds.left + EDGE, bounds.right - width - EDGE);
  const fitsBelow = at.y + height <= bounds.bottom - EDGE;
  const top = fitsBelow ? at.y : Math.max(bounds.top + EDGE, Math.min(at.y - height, bounds.bottom - height - EDGE));
  menu.style.left = `${Math.round(Math.min(Math.max(bounds.left + EDGE, at.x), maxLeft) - origin.left)}px`;
  menu.style.top = `${Math.round(top - origin.top)}px`;
}

/** A row inside an open dialog keeps its menu inside that dialog, where the dialog lets focus go. */
const hostFor = (anchor: HTMLElement | null): HTMLElement => anchor?.closest<HTMLElement>('[aria-modal="true"]') ?? document.body;

/**
 * A row's action menu, opened at the pointer or under the focused row control, kept inside the window and
 * marked as a shell popup so a native page window never paints over it. Arrow keys, Home and End move;
 * Enter or Space chooses; Escape or Tab closes and returns focus to the row; a press outside closes it.
 */
export function RowMenuPopup({ id, label, items, at, anchor, toggle, onChoose, onClose }: RowMenuPopupProps): ReactElement | null {
  const menu = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useLayoutEffect(() => { if (menu.current) place(menu.current, at, hostFor(anchor)); }, [anchor, at.x, at.y, items.length]);
  useEffect(() => { menu.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus({ preventScroll: true }); }, []);
  useEffect(() => {
    const inside = (target: EventTarget | null) => target instanceof Node && menu.current?.contains(target) === true;
    const outside = (event: Event) => {
      if (inside(event.target) || (toggle !== null && event.target instanceof Node && toggle.contains(event.target))) return;
      close.current(false);
    };
    const scrolled = (event: Event) => {
      if (inside(event.target)) return;
      if (event.target === document || (event.target instanceof Node && anchor !== null && event.target.contains(anchor))) close.current(false);
    };
    const away = () => close.current(false);
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('scroll', scrolled, true);
    window.addEventListener('resize', away);
    window.addEventListener('blur', away);
    return () => {
      document.removeEventListener('pointerdown', outside, true);
      document.removeEventListener('scroll', scrolled, true);
      window.removeEventListener('resize', away);
      window.removeEventListener('blur', away);
    };
  }, [anchor, toggle]);
  if (typeof document === 'undefined' || items.length === 0) return null;
  const keys = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    event.stopPropagation();
    if (event.key === 'Escape' || event.key === 'Tab') { event.preventDefault(); onClose(true); return; }
    if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) { event.preventDefault(); return; }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const buttons = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]'));
    if (buttons.length === 0) return;
    event.preventDefault();
    const index = buttons.indexOf(document.activeElement as HTMLElement);
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1
      : (index + (event.key === 'ArrowUp' ? -1 : 1) + buttons.length) % buttons.length;
    buttons[next]?.focus();
  };
  return createPortal(<div ref={menu} id={id} role="menu" aria-label={label} className="rowMenu"
    data-browser-overlay="row-menu" data-browser-overlay-rect="row-menu" style={{ left: at.x, top: at.y }}
    onKeyDown={keys} onClick={isolate} onPointerDown={isolate} onMouseDown={isolate} onDoubleClick={isolate}
    onContextMenu={(event) => { event.preventDefault(); event.stopPropagation(); }}
    onBlur={(event) => {
      const next = event.relatedTarget;
      if (next instanceof Node && (event.currentTarget.contains(next) || (toggle !== null && toggle.contains(next)))) return;
      onClose(false);
    }}>
    {items.map((item, index) => <Fragment key={`${item.key}:${item.actedOn}`}>
      {index > 0 && items[index - 1].group !== item.group && <div role="separator" className="rowMenu__separator" />}
      <button type="button" role="menuitem" tabIndex={-1} className={`target-size${item.group === 'danger' ? ' rowMenu__danger' : ''}`}
        onClick={() => onChoose(item)}>{item.label}</button>
    </Fragment>)}
  </div>, hostFor(anchor));
}
