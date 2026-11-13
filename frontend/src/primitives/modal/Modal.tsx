import {
  type HTMLAttributes,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
  type RefObject,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';
import {
  focusElement,
  focusInitialTarget,
  getTabbableElements,
  restoreFocus,
} from './focus';
import { makeBackgroundInert } from './inert';
import { inputMethodOwnsKey } from '../keyboard/inputMethodKey';
import './Modal.css';

export interface ModalProps
  extends Omit<
    HTMLAttributes<HTMLDivElement>,
    'children' | 'title' | 'onKeyDown'
  > {
  /** Whether the modal is currently mounted and interactive. */
  open: boolean;
  /** Called for Escape and the built-in close button. */
  onClose: () => void;
  /** Visible heading text/content; it also supplies aria-labelledby. */
  title: ReactNode;
  children: ReactNode;
  /** The named element that receives focus when the modal opens. */
  initialFocusRef?: RefObject<HTMLElement | null>;
  /** Marks the exact element to restore when the modal closes. */
  returnFocusRef?: RefObject<HTMLElement | null>;
  /** Optional focus target used when the return target has been removed. */
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  closeLabel?: string;
  hideCloseButton?: boolean;
  /** Optional controls beside the title, before the close button. */
  headerActions?: ReactNode;
}

export function Modal({
  open,
  onClose,
  title,
  children,
  initialFocusRef,
  returnFocusRef,
  fallbackFocusRef,
  closeLabel = 'Close dialog',
  hideCloseButton = false,
  headerActions,
  className,
  ...panelProps
}: ModalProps) {
  const panelRef = useRef<HTMLDivElement>(null);
  const invokerRef = useRef<HTMLElement | null>(null);
  const wasOpenRef = useRef(false);
  const openRef = useRef(open);
  const initialFocusRefRef = useRef(initialFocusRef);
  const returnFocusRefRef = useRef(returnFocusRef);
  const fallbackFocusRefRef = useRef(fallbackFocusRef);
  const [portalHost, setPortalHost] = useState<HTMLElement | null>(null);
  const reactId = useId();
  const titleId = `gormlin-modal-title-${reactId.replace(/:/g, '')}`;

  openRef.current = open;
  initialFocusRefRef.current = initialFocusRef;
  returnFocusRefRef.current = returnFocusRef;
  fallbackFocusRefRef.current = fallbackFocusRef;

  useLayoutEffect(() => {
    if (typeof document === 'undefined' || document.body === null) return;

    const host = document.createElement('div');
    host.className = 'gormlin-modal-root';
    host.setAttribute('data-gormlin-modal-root', '');
    document.body.appendChild(host);
    setPortalHost(host);
    return () => host.remove();
  }, []);

  // Capture before makeBackgroundInert runs so the trigger is still the active
  // element even in browsers that blur content when it becomes inert.
  useLayoutEffect(() => {
    if (!open || portalHost === null || wasOpenRef.current) return;

    invokerRef.current =
      returnFocusRefRef.current?.current ??
      (document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null);
    wasOpenRef.current = true;
  }, [open, portalHost]);

  useLayoutEffect(() => {
    if (!open || portalHost === null || document.body === null) return;
    return makeBackgroundInert(portalHost);
  }, [open, portalHost]);

  useLayoutEffect(() => {
    if (!open || portalHost === null || panelRef.current === null) return;

    const panel = panelRef.current;
    const handleFocusIn = (event: globalThis.FocusEvent) => {
      const target = event.target;
      if (
        !openRef.current ||
        (target instanceof Node && panel.contains(target))
      ) {
        return;
      }

      event.preventDefault();
      event.stopPropagation();
      focusInitialTarget(panel, initialFocusRefRef.current);
    };

    document.addEventListener('focusin', handleFocusIn, true);
    return () => document.removeEventListener('focusin', handleFocusIn, true);
  }, [open, portalHost]);

  useLayoutEffect(() => {
    if (!open || portalHost === null || panelRef.current === null) return;

    focusInitialTarget(panelRef.current, initialFocusRefRef.current);
    return () => {
      if (!wasOpenRef.current) return;

      wasOpenRef.current = false;
      restoreFocus(
        invokerRef.current,
        fallbackFocusRefRef.current?.current ?? null,
      );
      invokerRef.current = null;
    };
  }, [open, portalHost]);

  if (!open || portalHost === null) return null;

  const panelClassName =
    className === undefined
      ? 'gormlin-modal-panel'
      : `gormlin-modal-panel ${className}`;
  const handleKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    // Esc or Tab that an input method in one of the dialog's fields is using neither closes nor moves focus.
    if (inputMethodOwnsKey(event, 'modal', 'shell')) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      onClose();
      return;
    }
    if (event.key !== 'Tab') return;

    const panel = panelRef.current;
    if (panel === null) return;

    const tabbableElements = getTabbableElements(panel);
    if (tabbableElements.length === 0) {
      event.preventDefault();
      focusElement(panel);
      return;
    }

    const activeElement = document.activeElement;
    const activeIndex =
      activeElement instanceof HTMLElement
        ? tabbableElements.indexOf(activeElement)
        : -1;
    const atBoundary = event.shiftKey
      ? activeIndex <= 0
      : activeIndex === tabbableElements.length - 1 || activeIndex === -1;

    if (!atBoundary) return;

    event.preventDefault();
    const nextIndex = event.shiftKey
      ? tabbableElements.length - 1
      : 0;
    focusElement(tabbableElements[nextIndex]);
  };

  return createPortal(
    <div className="gormlin-modal-backdrop" data-modal-backdrop>
      <div
        {...panelProps}
        ref={panelRef}
        className={panelClassName}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        onKeyDown={handleKeyDown}
      >
        <div className="gormlin-modal-header">
          <h2 className="gormlin-modal-title" id={titleId}>
            {title}
          </h2>
          {headerActions}
          {!hideCloseButton && (
            <button
              type="button"
              className="gormlin-modal-close"
              aria-label={closeLabel}
              onClick={onClose}
            >
              <span aria-hidden="true">×</span>
            </button>
          )}
        </div>
        <div className="gormlin-modal-content">{children}</div>
      </div>
    </div>,
    portalHost,
  );
}

export default Modal;
