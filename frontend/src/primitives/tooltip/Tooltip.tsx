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
  useRef,
  useState,
} from 'react';
import '../focus/focus.css';
import './Tooltip.css';

const CLOSE_DELAY_MS = 300;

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
        <span id={tooltipId} className="tooltip__content" role="tooltip">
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
