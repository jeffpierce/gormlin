import './pointerDrag.css';

export interface DragPoint { readonly x: number; readonly y: number }

/** Why a drag ended without a drop. */
export type DragCancelCause = 'escape' | 'pointer_cancel' | 'capture_lost' | 'released_outside' | 'window_blur';

export interface PointerDragHandlers {
  readonly onStart: (point: DragPoint) => void;
  readonly onMove: (point: DragPoint) => void;
  readonly onDrop: (point: DragPoint) => void;
  readonly onCancel: (cause: DragCancelCause) => void;
}

/** The parts of a React or DOM pointerdown event a drag reads. */
export interface DragPress {
  readonly button: number;
  readonly isPrimary: boolean;
  readonly pointerId: number;
  readonly clientX: number;
  readonly clientY: number;
  readonly currentTarget: EventTarget | null;
}

/** A press turns into a drag only after the pointer has travelled this far, so a click stays a click. */
export const DRAG_THRESHOLD_PX = 6;
const DRAGGING_ATTRIBUTE = 'data-pointer-dragging';

/** The release that ends a drag would also click the pressed element; that one click is swallowed. */
function swallowNextClick(): void {
  const swallow = (event: MouseEvent): void => { event.preventDefault(); event.stopPropagation(); };
  window.addEventListener('click', swallow, { capture: true, once: true });
  window.setTimeout(() => window.removeEventListener('click', swallow, { capture: true }), 0);
}

/**
 * Follows one press with pointer events. Once the pointer has moved past the
 * threshold, the pressed element holds pointer capture and the handlers see
 * every move. The drag ends without a drop when Escape is pressed, the
 * pointer is cancelled, capture is lost, the window loses focus, or a move
 * arrives with the button already up: the release happened over a window
 * this page cannot see (an embedded browser page is its own native window),
 * so nothing is dropped where the pointer happens to be next.
 */
export function beginPointerDrag(press: DragPress, handlers: PointerDragHandlers): void {
  if (press.button !== 0 || !press.isPrimary || !(press.currentTarget instanceof HTMLElement)) return;
  const element = press.currentTarget;
  const pointerId = press.pointerId;
  const start: DragPoint = { x: press.clientX, y: press.clientY };
  let dragging = false;
  let finished = false;
  const at = (event: PointerEvent): DragPoint => ({ x: event.clientX, y: event.clientY });

  const finish = (): boolean => {
    if (finished) return false;
    finished = true;
    window.removeEventListener('pointermove', move, true);
    window.removeEventListener('pointerup', up, true);
    window.removeEventListener('pointercancel', cancel, true);
    window.removeEventListener('keydown', key, true);
    window.removeEventListener('blur', blur);
    element.removeEventListener('lostpointercapture', lost);
    document.documentElement.removeAttribute(DRAGGING_ATTRIBUTE);
    if (element.hasPointerCapture(pointerId)) element.releasePointerCapture(pointerId);
    if (dragging) swallowNextClick();
    return dragging;
  };
  const end = (cause: DragCancelCause): void => { if (finish()) handlers.onCancel(cause); };

  function move(event: PointerEvent): void {
    if (finished || event.pointerId !== pointerId) return;
    if ((event.buttons & 1) === 0) { end('released_outside'); return; }
    if (!dragging) {
      if (Math.hypot(event.clientX - start.x, event.clientY - start.y) < DRAG_THRESHOLD_PX) return;
      dragging = true;
      // Capture can fail when the pointer is already gone; the window listeners still follow it.
      try { element.setPointerCapture(pointerId); } catch { /* no capture */ }
      element.addEventListener('lostpointercapture', lost);
      document.documentElement.setAttribute(DRAGGING_ATTRIBUTE, '');
      handlers.onStart(at(event));
    }
    handlers.onMove(at(event));
  }
  function up(event: PointerEvent): void {
    if (finished || event.pointerId !== pointerId) return;
    if (finish()) handlers.onDrop(at(event));
  }
  function cancel(event: PointerEvent): void { if (event.pointerId === pointerId) end('pointer_cancel'); }
  function lost(): void { end('capture_lost'); }
  function blur(): void { end('window_blur'); }
  function key(event: KeyboardEvent): void {
    if (!dragging || event.key !== 'Escape') return;
    event.preventDefault(); event.stopPropagation();
    end('escape');
  }

  window.addEventListener('pointermove', move, true);
  window.addEventListener('pointerup', up, true);
  window.addEventListener('pointercancel', cancel, true);
  window.addEventListener('keydown', key, true);
  window.addEventListener('blur', blur);
}
