import { useCallback, useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type RefObject } from 'react';
import { beginPointerDrag } from './pointerDrag';

/** Where a moved panel's top-left corner is, in window pixels; null while it sits where its stylesheet anchors it. */
export interface PanelPosition { readonly left: number; readonly top: number }

/** How much of a panel must stay inside the window, so it can always be grabbed again. */
const KEEP_VISIBLE_PX = 48;
const STEP_PX = 16;
const LARGE_STEP_PX = 64;

function read(key: string): PanelPosition | null {
  try {
    const value = JSON.parse(window.localStorage.getItem(key) ?? 'null') as { left?: unknown; top?: unknown } | null;
    return value !== null && typeof value.left === 'number' && typeof value.top === 'number' && Number.isFinite(value.left) && Number.isFinite(value.top)
      ? { left: value.left, top: value.top } : null;
  } catch { return null; }
}

function write(key: string, position: PanelPosition | null): void {
  // A remembered position is a convenience; the panel works without storage.
  try { if (position === null) window.localStorage.removeItem(key); else window.localStorage.setItem(key, JSON.stringify(position)); } catch { /* not remembered */ }
}

/** Keeps the panel reachable: its top edge inside the window and at least a strip of it visible on each axis. */
export function clampPanelPosition(position: PanelPosition, size: { readonly width: number; readonly height: number }, viewport: { readonly width: number; readonly height: number }): PanelPosition {
  const left = Math.min(Math.max(position.left, KEEP_VISIBLE_PX - size.width), viewport.width - KEEP_VISIBLE_PX);
  const top = Math.min(Math.max(position.top, 0), Math.max(0, viewport.height - KEEP_VISIBLE_PX));
  return { left: Math.round(left), top: Math.round(top) };
}

export interface MovablePanel {
  /** Inline style for the panel: empty while it is anchored by its stylesheet. */
  readonly style: CSSProperties;
  readonly moved: boolean;
  /** Spread on the panel's header: pressing it and moving drags the panel. A press on a control inside it is left alone. */
  readonly dragProps: { readonly onPointerDown: (event: ReactPointerEvent<HTMLElement>) => void };
  /** Spread on the move control: arrow keys move the panel (Shift for larger steps), Home puts it back. */
  readonly keyProps: { readonly onKeyDown: (event: ReactKeyboardEvent<HTMLElement>) => void };
  /** Moves the panel to the other side of the window without dragging. */
  readonly toOtherSide: () => void;
  /** Puts the panel back where its stylesheet anchors it. */
  readonly reset: () => void;
}

/**
 * Lets a floating panel be moved: by dragging its header, by arrow keys on its
 * move control, or to the other side of the window with one press. The place
 * is remembered per viewer and kept inside the window when it resizes.
 */
export function useMovablePanel(panel: RefObject<HTMLElement | null>, storageKey: string, open: boolean): MovablePanel {
  const [position, setPosition] = useState<PanelPosition | null>(() => read(storageKey));
  const latest = useRef(position);
  latest.current = position;

  const place = useCallback((next: PanelPosition | null, remember: boolean) => {
    const element = panel.current;
    const clamped = next === null || element === null ? next
      : clampPanelPosition(next, element.getBoundingClientRect(), { width: window.innerWidth, height: window.innerHeight });
    latest.current = clamped;
    setPosition(clamped);
    if (remember) write(storageKey, clamped);
  }, [panel, storageKey]);

  // A remembered place is brought back inside the window when the panel opens and when the window resizes.
  useLayoutEffect(() => { if (open && latest.current !== null) place(latest.current, false); }, [open, place]);
  useEffect(() => {
    if (!open) return undefined;
    const resize = () => { if (latest.current !== null) place(latest.current, false); };
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, [open, place]);

  const current = (): PanelPosition | null => {
    if (latest.current !== null) return latest.current;
    const box = panel.current?.getBoundingClientRect();
    return box ? { left: box.left, top: box.top } : null;
  };

  const onPointerDown = (event: ReactPointerEvent<HTMLElement>) => {
    // Buttons, links and fields in the header keep their own press; only the header itself drags.
    if (event.target instanceof Element && event.target.closest('button, a, input, select, textarea') !== null) return;
    const from = current();
    if (from === null) return;
    const press = { x: event.clientX, y: event.clientY };
    beginPointerDrag(event, {
      onStart: () => undefined,
      onMove: (point) => place({ left: from.left + point.x - press.x, top: from.top + point.y - press.y }, false),
      onDrop: (point) => place({ left: from.left + point.x - press.x, top: from.top + point.y - press.y }, true),
      onCancel: () => place(read(storageKey), false),
    });
  };

  const onKeyDown = (event: ReactKeyboardEvent<HTMLElement>) => {
    const step = event.shiftKey ? LARGE_STEP_PX : STEP_PX;
    const delta = event.key === 'ArrowLeft' ? { x: -step, y: 0 } : event.key === 'ArrowRight' ? { x: step, y: 0 }
      : event.key === 'ArrowUp' ? { x: 0, y: -step } : event.key === 'ArrowDown' ? { x: 0, y: step } : null;
    if (event.key === 'Home') { event.preventDefault(); place(null, true); return; }
    const from = delta === null ? null : current();
    if (delta === null || from === null) return;
    event.preventDefault();
    place({ left: from.left + delta.x, top: from.top + delta.y }, true);
  };

  const toOtherSide = () => {
    const box = panel.current?.getBoundingClientRect();
    if (!box) return;
    const margin = Math.max(0, Math.min(box.left, window.innerWidth - box.right));
    const onRight = box.left + box.width / 2 >= window.innerWidth / 2;
    place({ left: onRight ? margin : window.innerWidth - box.width - margin, top: box.top }, true);
  };

  return {
    // The top is also given as a custom property, so the panel's stylesheet can keep its height inside the window.
    style: position === null ? {} : { left: position.left, top: position.top, right: 'auto', bottom: 'auto', ['--movable-panel-top' as string]: `${position.top}px` },
    moved: position !== null,
    dragProps: { onPointerDown },
    keyProps: { onKeyDown },
    toOtherSide,
    reset: () => place(null, true),
  };
}
