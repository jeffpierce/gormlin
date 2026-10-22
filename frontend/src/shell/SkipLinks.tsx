import { useCallback, useEffect, useRef, type MouseEvent } from 'react';
import '../primitives/focus';
import './a11y.css';

interface SkipTarget {
  readonly label: string;
  readonly selector: string;
}

export interface SkipLinksProps {
  readonly onSkipChat?: () => void;
  readonly onSkipStage?: () => void;
}

/**
 * Four skip-link targets. The redesign keeps three durable focus zones —
 * topbar, chat, stage — plus a fourth dedicated specifically to the stage
 * tab bar, called out separately because a keyboard user skipping shell
 * chrome may want the mounted surface's content, not the tab strip that
 * selects it.
 *
 * - top bar -> the session picker, first control of the topbar zone.
 * - chat -> the composer input, entry point of the chat zone.
 * - stage -> the mounted surface's own content region (Board/Browser/Jobs/
 *   Admin/Teams), skipping past the tab bar entirely.
 * - stage tab bar -> the tab strip itself, also the stage zone's documented
 *   F6 entry point.
 *
 * Source: design/reference/gormlin-ui-redesign-2026-08-28/README.md:377
 * ("New set: chat, stage, stage tab bar, top bar."); designs/Gormlin A11y
 * Pass.dc.html:417 (zone 3 "stage" entry is [data-stage-tabs]) and :577
 * ("the redesign needs its own three, plus one for the stage tab bar.").
 */
const SKIP_TARGETS: readonly SkipTarget[] = [
  { label: 'Skip to top bar', selector: '[data-session-picker]' },
  { label: 'Skip to chat', selector: '[data-conversation-input]' },
  { label: 'Skip to stage', selector: '[data-stage-content]' },
  { label: 'Skip to stage tab bar', selector: '[data-stage-tabs]' },
];

const FOCUSABLE_SELECTOR = 'button:not([disabled]),textarea:not([disabled]),input:not([disabled]),select:not([disabled]),a[href],[tabindex]:not([tabindex="-1"])';

function visible(element: HTMLElement): boolean {
  if (!element.isConnected || typeof window === 'undefined') return false;
  const style = window.getComputedStyle(element);
  if (style.display === 'none' || style.visibility === 'hidden' || element.matches(':disabled')) return false;
  const rect = element.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0 && element.getClientRects().length > 0;
}

function resolveTarget(selector: string): HTMLElement | null {
  if (typeof document === 'undefined') return null;
  const root = document.querySelector<HTMLElement>(selector);
  if (root === null || !visible(root)) return null;
  const activeTab = selector === '[data-stage-tabs]' ? root.querySelector<HTMLElement>('[role="tab"][tabindex="0"]') : null;
  if (activeTab !== null && visible(activeTab)) return activeTab;
  if (root.matches(FOCUSABLE_SELECTOR)) return root;
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).find(visible) ?? null;
}

function scrollWithinOwner(element: HTMLElement): void {
  if (typeof window === 'undefined') return;
  let owner = element.parentElement;
  while (owner !== null && owner !== document.body && owner !== document.documentElement) {
    const style = window.getComputedStyle(owner);
    if (/(auto|scroll|overlay)/.test(style.overflowY) && owner.scrollHeight > owner.clientHeight) break;
    owner = owner.parentElement;
  }
  if (owner === null || owner === document.body || owner === document.documentElement) return;
  const ownerRect = owner.getBoundingClientRect();
  const top = ownerRect.top + owner.clientTop;
  const bottom = top + owner.clientHeight;
  const targetRect = element.getBoundingClientRect();
  if (targetRect.top < top) owner.scrollTop += targetRect.top - top;
  else if (targetRect.bottom > bottom) owner.scrollTop += targetRect.bottom - bottom;
}

export function focusSkipTarget(selector: string): boolean {
  if (typeof document === 'undefined') return false;

  const element = resolveTarget(selector);
  if (element === null) return false;

  const hadTabIndex = element.hasAttribute('tabindex');
  if (!hadTabIndex) {
    // Landmarks are not natively focusable; give one just long enough to
    // receive focus, then drop it again so it does not become a permanent,
    // unexpected tab stop.
    element.setAttribute('tabindex', '-1');
  }

  element.focus({ preventScroll: true });
  const landed = document.activeElement === element || element.contains(document.activeElement);
  if (!landed) {
    if (!hadTabIndex) element.removeAttribute('tabindex');
    return false;
  }
  scrollWithinOwner(element);

  if (!hadTabIndex) {
    const clearTabIndex = () => {
      element.removeAttribute('tabindex');
      element.removeEventListener('blur', clearTabIndex);
    };
    element.addEventListener('blur', clearTabIndex, { once: true });
  }
  return true;
}

/**
 * Four skip links, visually hidden until focused, that jump keyboard and
 * assistive-tech users past shell chrome straight to a landmark. Mount once,
 * as the very first thing in the document, so these are the first tab stops.
 */
export function SkipLinks({ onSkipChat, onSkipStage }: SkipLinksProps) {
  const navRef = useRef<HTMLElement | null>(null);
  const entryArmed = useRef(true);

  useEffect(() => {
    if (typeof document === 'undefined' || document.querySelector('[data-shell-mode="onboarding"]')) return undefined;
    const disarm = (): void => { entryArmed.current = false; };
    const handlePointerDown = (): void => disarm();
    const handleKeyDown = (event: KeyboardEvent): void => {
      if (!entryArmed.current) return;
      if (event.defaultPrevented || Array.from(document.querySelectorAll<HTMLElement>('[role="dialog"][aria-modal="true"],dialog[open]')).some(visible)) { disarm(); return; }
      if (event.key === 'Shift' || event.key === 'Control' || event.key === 'Alt' || event.key === 'Meta') return;
      if (event.key === 'Tab' && !event.ctrlKey && !event.altKey && !event.metaKey) {
        const links = navRef.current?.querySelectorAll<HTMLButtonElement>('.gormlin-skip-link');
        const target = links?.[event.shiftKey ? links.length - 1 : 0];
        if (target !== undefined) {
          event.preventDefault();
          target.focus({ preventScroll: true });
        }
        entryArmed.current = false;
        return;
      }
      // F6 and every other deliberate key leave ordinary browser traversal
      // and the existing durable-zone handler in charge from now on.
      disarm();
    };
    document.addEventListener('pointerdown', handlePointerDown, true);
    document.addEventListener('keydown', handleKeyDown, true);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown, true);
      document.removeEventListener('keydown', handleKeyDown, true);
    };
  }, []);

  const handleClick = useCallback(
    (selector: string) => (event: MouseEvent<HTMLButtonElement>) => {
      event.preventDefault();
      if (selector === '[data-conversation-input]' && onSkipChat !== undefined) {
        onSkipChat();
        return;
      }
      if (selector === '[data-stage-content]' && onSkipStage !== undefined) {
        onSkipStage();
        return;
      }
      focusSkipTarget(selector);
    },
    [onSkipChat, onSkipStage],
  );

  return (
    <nav ref={navRef} className="gormlin-skip-links" aria-label="Skip links">
      {SKIP_TARGETS.map(({ label, selector }) => (
        <button
          key={selector}
          type="button"
          className="gormlin-skip-link"
          onClick={handleClick(selector)}
        >
          {label}
        </button>
      ))}
    </nav>
  );
}

export default SkipLinks;
