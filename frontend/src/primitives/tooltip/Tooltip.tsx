import {
  cloneElement,
  type FocusEvent as ReactFocusEvent,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactElement,
  type ReactNode,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import '../focus/focus.css';
import './Tooltip.css';

const CLOSE_DELAY_MS = 300;
/** Space kept between an open tooltip and the window edge. */
const EDGE_MARGIN_PX = 8;

/** Only one tooltip is open at a time: opening announces itself and every other open tooltip closes. */
const OPENED_EVENT = 'gormlin:tooltip-opened';

/** The horizontal span an open tooltip can be seen in: the window, narrowed by every ancestor that
 * clips its overflow (the chat column cuts off anything past its edge). */
function visibleSpan(node: HTMLElement): { readonly left: number; readonly right: number } {
  let left = 0;
  let right = document.documentElement.clientWidth || window.innerWidth;
  for (let el = node.parentElement; el; el = el.parentElement) {
    if (getComputedStyle(el).overflowX === 'visible') continue;
    const box = el.getBoundingClientRect();
    left = Math.max(left, box.left);
    right = Math.min(right, box.right);
  }
  return { left, right };
}

/** Shifts an open tooltip sideways so it stays inside the window and its clipping panel: a trigger
 * near an edge (the usage strip's context meter at the left) no longer pushes half its centred
 * tooltip out of sight. */
function keepInsideWindow(node: HTMLElement | null): void {
  if (!node || typeof window === 'undefined') return;
  node.style.setProperty('--tooltip-shift-x', '0px');
  const rect = node.getBoundingClientRect();
  const span = visibleSpan(node);
  const shift = rect.left < span.left + EDGE_MARGIN_PX ? span.left + EDGE_MARGIN_PX - rect.left
    : rect.right > span.right - EDGE_MARGIN_PX ? span.right - EDGE_MARGIN_PX - rect.right : 0;
  node.style.setProperty('--tooltip-shift-x', `${Math.round(shift)}px`);
}

export type TooltipPlacement = 'top' | 'right' | 'bottom' | 'left';

export interface TooltipTriggerProps {
  readonly 'aria-describedby'?: string;
}

export interface TooltipProps {
  /** A single focusable or otherwise named element; it is never replaced by a title attribute. */
  readonly children: ReactElement<TooltipTriggerProps>;
  readonly content: ReactNode;
  readonly placement?: TooltipPlacement;
  readonly open?: boolean;
  readonly defaultOpen?: boolean;
  readonly onOpenChange?: (open: boolean) => void;
  readonly disabled?: boolean;
  readonly className?: string;
}

function joinIds(...ids: Array<string | undefined>): string | undefined {
  const result = ids.filter((id): id is string => id !== undefined && id !== '');
  return result.length === 0 ? undefined : result.join(' ');
}

export function Tooltip({
  children,
  content,
  placement = 'top',
  open,
  defaultOpen = false,
  onOpenChange,
  disabled = false,
  className,
}: TooltipProps) {
  const rootRef = useRef<HTMLSpanElement | null>(null);
  const contentRef = useRef<HTMLSpanElement | null>(null);
  const closeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pointerInsideRef = useRef(false);
  const focusInsideRef = useRef(false);
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const [announcement, setAnnouncement] = useState('');
  const generatedId = useId().replace(/:/g, '');
  const tooltipId = `gormlin-tooltip-${generatedId}`;
  const isOpen = !disabled && (open ?? uncontrolledOpen);

  const clearCloseTimer = useCallback(() => {
    if (closeTimerRef.current === null) return;
    clearTimeout(closeTimerRef.current);
    closeTimerRef.current = null;
  }, []);

  const requestOpen = useCallback(
    (nextOpen: boolean) => {
      if (disabled) return;
      if (open === undefined) setUncontrolledOpen(nextOpen);
      if (nextOpen !== isOpen) {
        onOpenChange?.(nextOpen);
        setAnnouncement(nextOpen ? 'Additional information shown.' : 'Tooltip dismissed.');
      }
    },
    [disabled, isOpen, onOpenChange, open],
  );

  const scheduleClose = useCallback(() => {
    clearCloseTimer();
    closeTimerRef.current = setTimeout(() => {
      closeTimerRef.current = null;
      if (!pointerInsideRef.current && !focusInsideRef.current) requestOpen(false);
    }, CLOSE_DELAY_MS);
  }, [clearCloseTimer, requestOpen]);

  useEffect(() => clearCloseTimer, [clearCloseTimer]);
  useEffect(() => {
    if (!isOpen) return undefined;
    window.dispatchEvent(new CustomEvent(OPENED_EVENT, { detail: tooltipId }));
    const closeForOther = (event: Event) => {
      if ((event as CustomEvent<string>).detail === tooltipId) return;
      pointerInsideRef.current = false;
      focusInsideRef.current = false;
      clearCloseTimer();
      requestOpen(false);
    };
    window.addEventListener(OPENED_EVENT, closeForOther);
    return () => window.removeEventListener(OPENED_EVENT, closeForOther);
  }, [isOpen, tooltipId, clearCloseTimer, requestOpen]);
  useLayoutEffect(() => {
    if (isOpen) keepInsideWindow(contentRef.current);
  }, [content, isOpen]);

  const handlePointerEnter = useCallback(() => {
    if (disabled) return;
    pointerInsideRef.current = true;
    clearCloseTimer();
    requestOpen(true);
  }, [clearCloseTimer, disabled, requestOpen]);

  const handlePointerLeave = useCallback(() => {
    pointerInsideRef.current = false;
    scheduleClose();
  }, [scheduleClose]);

  const handleFocus = useCallback(() => {
    if (disabled) return;
    focusInsideRef.current = true;
    clearCloseTimer();
    requestOpen(true);
  }, [clearCloseTimer, disabled, requestOpen]);

  const handleBlur = useCallback(
    (event: ReactFocusEvent<HTMLSpanElement>) => {
      const nextTarget = event.relatedTarget;
      if (nextTarget instanceof Node && rootRef.current?.contains(nextTarget)) return;
      focusInsideRef.current = false;
      scheduleClose();
    },
    [scheduleClose],
  );

  const handleKeyDown = useCallback(
    (event: ReactKeyboardEvent<HTMLSpanElement>) => {
      if (event.key !== 'Escape' || !isOpen) return;
      event.preventDefault();
      event.stopPropagation();
      clearCloseTimer();
      requestOpen(false);
    },
    [clearCloseTimer, isOpen, requestOpen],
  );

  const handleTouch = useCallback(
    (event: ReactPointerEvent<HTMLSpanElement>) => {
      if (event.pointerType !== 'touch' || disabled) return;
      if (isOpen) {
        pointerInsideRef.current = false;
        focusInsideRef.current = false;
        requestOpen(false);
      } else {
        pointerInsideRef.current = true;
        requestOpen(true);
      }
    },
    [disabled, isOpen, requestOpen],
  );

  const existingDescribedBy = children.props['aria-describedby'];
  const describedBy = isOpen
    ? joinIds(existingDescribedBy, tooltipId)
    : existingDescribedBy;
  const trigger = cloneElement(children, {
    'aria-describedby': describedBy,
  });

  return (
    <span
      ref={rootRef}
      className={['tooltip', className].filter(Boolean).join(' ')}
      data-open={isOpen ? 'true' : 'false'}
      data-placement={placement}
      onPointerEnter={handlePointerEnter}
      onPointerLeave={handlePointerLeave}
      onPointerDown={handleTouch}
      onFocusCapture={handleFocus}
      onBlurCapture={handleBlur}
      onKeyDownCapture={handleKeyDown}
    >
      {trigger}
      {isOpen ? (
        <span ref={contentRef} id={tooltipId} className="tooltip__content" role="tooltip">
          {content}
        </span>
      ) : null}
      <span className="tooltip__sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </span>
    </span>
  );
}

export default Tooltip;
