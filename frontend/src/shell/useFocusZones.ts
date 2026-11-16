import { useCallback, useEffect, useRef, useState } from 'react';
import { wrapTabInRoot, zoneAnnouncement } from './focusZoneTabs';

export type FocusZone = 'topbar' | 'chat' | 'stage';

export const FOCUS_ZONES: readonly FocusZone[] = ['topbar', 'chat', 'stage'];

export type FocusZoneSnapshot = {
  readonly zone: FocusZone | null;
  readonly source: 'focus' | 'keyboard' | 'pointer' | 'request';
  readonly revision: number;
};

const focusZoneSubscribers = new Set<(snapshot: FocusZoneSnapshot | null) => void>();
let focusZoneSnapshot: FocusZoneSnapshot | null = null;
let focusZoneRevision = 0;

function publishFocusZone(zone: FocusZone | null, source: FocusZoneSnapshot['source']): number {
  const revision = ++focusZoneRevision;
  focusZoneSnapshot = { zone, source, revision };
  for (const listener of focusZoneSubscribers) listener(focusZoneSnapshot);
  return revision;
}

export function getFocusZoneSnapshot(): FocusZoneSnapshot | null {
  return focusZoneSnapshot;
}

export function subscribeFocusZoneSnapshot(listener: (snapshot: FocusZoneSnapshot | null) => void): () => void {
  focusZoneSubscribers.add(listener);
  listener(focusZoneSnapshot);
  return () => focusZoneSubscribers.delete(listener);
}

function clearFocusZoneRequest(revision?: number): void {
  if (focusZoneSnapshot?.source !== 'request' || (revision !== undefined && focusZoneSnapshot.revision !== revision)) return;
  publishFocusZone(null, 'focus');
}

export function clearFocusZoneIntent(): void {
  clearFocusZoneRequest();
}

const nativeFocusExitEvent = 'gormlin:native-browser-focus-exit';
type NativeFocusExit = { backward: boolean };
/** Called only by the shell consumer of a current, forwarded host receipt. */
export function requestNativeFocusExit(backward: boolean): void {
  window.dispatchEvent(new CustomEvent<NativeFocusExit>(nativeFocusExitEvent, { detail: { backward } }));
}

const ENTRY_SELECTORS: Record<FocusZone, string> = {
  topbar: '[data-session-picker]',
  chat: '[data-conversation-input]',
  stage: '[data-stage-tabs]',
};

export interface UseFocusZonesOptions {
  /** Called after a zone receives focus, for the polite live region. */
  announce?: (message: string) => void;
  initialZone?: FocusZone;
  /** Reveal a collapsed/compact surface before restoring its focus. */
  revealZone?: (zone: FocusZone) => void;
}

export interface UseFocusZonesResult {
  activeZone: FocusZone;
  focusZone: (zone: FocusZone, expectedIntentRevision?: number) => boolean;
  focusNextZone: (backward?: boolean) => boolean;
  requestFocusZoneIntent: (zone: FocusZone) => number;
}

function isFocusZone(value: string): value is FocusZone {
  return (FOCUS_ZONES as readonly string[]).includes(value);
}

function zoneRoot(zone: FocusZone): HTMLElement | null {
  if (typeof document === 'undefined') return null;
  return document.querySelector<HTMLElement>(`[data-focus-zone="${zone}"]`);
}

function isVisible(target: HTMLElement): boolean {
  if (!target.isConnected || typeof window === 'undefined' || target.closest('[hidden],[inert],[aria-hidden="true"]')) return false;
  const style = window.getComputedStyle(target);
  if (style.display === 'none' || style.visibility === 'hidden' || target.matches(':disabled')) return false;
  const rect = target.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0 && target.getClientRects().length > 0;
}

function entry(zone: FocusZone): HTMLElement | null {
  const root = document.querySelector<HTMLElement>(ENTRY_SELECTORS[zone]);
  if (root === null || !isVisible(root)) return null;
  const activeTab = zone === 'stage' ? root.querySelector<HTMLElement>('[role="tab"][tabindex="0"]') : null;
  if (activeTab !== null && isVisible(activeTab)) return activeTab;
  if (root.matches('button,textarea,input,select,a,summary,[tabindex]:not([tabindex="-1"])')) return root;
  return Array.from(root.querySelectorAll<HTMLElement>('button:not([disabled]),textarea:not([disabled]),input:not([disabled]),select:not([disabled]),a[href],[tabindex]:not([tabindex="-1"])')).find(isVisible) ?? null;
}

function belongsToZone(target: HTMLElement, zone: FocusZone): boolean {
  const root = zoneRoot(zone);
  return root !== null && target.closest('[data-focus-zone]') === root;
}

function focusZoneForTarget(target: EventTarget | null): FocusZone | null {
  if (!(target instanceof Element)) return null;
  const zone = target.closest<HTMLElement>('[data-focus-zone]')?.dataset.focusZone ?? '';
  return isFocusZone(zone) ? zone : null;
}

function focusRemembered(target: HTMLElement | null): boolean {
  if (target === null || !isVisible(target)) return false;
  target.focus({ preventScroll: true });
  return typeof document === 'undefined' || document.activeElement === target || target.contains(document.activeElement);
}

/**
 * The keyboard boundary for the shell. There are deliberately three zones;
 * the entry attributes are the only DOM contract this hook requires.
 */
export function useFocusZones(
  options: UseFocusZonesOptions = {},
): UseFocusZonesResult {
  const [activeZone, setActiveZone] = useState<FocusZone>(
    options.initialZone ?? 'topbar',
  );
  const activeZoneRef = useRef<FocusZone>(options.initialZone ?? 'topbar');
  const memory = useRef<Partial<Record<FocusZone, HTMLElement>>>({});
  const announceRef = useRef(options.announce);
  announceRef.current = options.announce;
  const revealRef = useRef(options.revealZone);
  revealRef.current = options.revealZone;
  const pendingFocus = useRef<number>();
  const pendingIntentRevision = useRef<number>();

  const cancelPendingFocus = useCallback((): void => {
    if (pendingFocus.current !== undefined) cancelAnimationFrame(pendingFocus.current);
    pendingFocus.current = undefined;
    if (pendingIntentRevision.current !== undefined) clearFocusZoneRequest(pendingIntentRevision.current);
    pendingIntentRevision.current = undefined;
  }, []);

  const requestFocusZoneIntent = useCallback((zone: FocusZone): number => {
    if (!isFocusZone(zone)) return -1;
    cancelPendingFocus();
    const revision = publishFocusZone(zone, 'request');
    pendingIntentRevision.current = revision;
    return revision;
  }, [cancelPendingFocus]);

  const setActive = useCallback((zone: FocusZone): void => {
    activeZoneRef.current = zone;
    setActiveZone(zone);
    for (const candidate of FOCUS_ZONES) {
      const target = zoneRoot(candidate);
      if (target === null) continue;
      if (candidate === zone) target.setAttribute('data-focus-zone-active', '');
      else target.removeAttribute('data-focus-zone-active');
    }
  }, []);

  const focusZone = useCallback((zone: FocusZone, expectedIntentRevision?: number): boolean => {
    if (!isFocusZone(zone)) return false;
    if (expectedIntentRevision !== undefined) {
      const current = focusZoneSnapshot;
      if (current?.source === 'focus' && current.zone === zone) {
        if (pendingIntentRevision.current === expectedIntentRevision) pendingIntentRevision.current = undefined;
        return true;
      }
      if (current?.source !== 'request' || current.revision !== expectedIntentRevision) {
        if (pendingIntentRevision.current === expectedIntentRevision) pendingIntentRevision.current = undefined;
        return false;
      }
    }
    const restore = (): boolean => {
      const remembered = memory.current[zone];
      const target = remembered && belongsToZone(remembered, zone) && isVisible(remembered)
        ? remembered : entry(zone);
      if (!focusRemembered(target)) return false;
      publishFocusZone(zone, 'focus');
      setActive(zone);
      memory.current[zone] = target!;
      announceRef.current?.(`Focus zone changed — ${zoneAnnouncement(zone)}`);
      return true;
    };
    requestFocusZoneIntent(zone);
    if (restore()) { pendingIntentRevision.current = undefined; return true; }
    if (!revealRef.current) {
      cancelPendingFocus();
      return false;
    }
    revealRef.current(zone);
    const revision = pendingIntentRevision.current;
    pendingFocus.current = requestAnimationFrame(() => {
      pendingFocus.current = undefined;
      const current = focusZoneSnapshot;
      if (current?.source === 'focus' && current.zone === zone) {
        pendingIntentRevision.current = undefined;
        return;
      }
      if (current?.source !== 'request' || current.revision !== revision) {
        if (pendingIntentRevision.current === revision) pendingIntentRevision.current = undefined;
        return;
      }
      if (restore()) pendingIntentRevision.current = undefined;
      else {
        clearFocusZoneRequest(revision);
        if (pendingIntentRevision.current === revision) pendingIntentRevision.current = undefined;
      }
    });
    return true;
  }, [cancelPendingFocus, requestFocusZoneIntent, setActive]);

  const focusNextZone = useCallback((backward = false): boolean => {
    const current = FOCUS_ZONES.indexOf(activeZoneRef.current);
    const direction = backward ? -1 : 1;
    for (let offset = 1; offset <= FOCUS_ZONES.length; offset += 1) {
      const next = (current + direction * offset + FOCUS_ZONES.length * 2) % FOCUS_ZONES.length;
      if (focusZone(FOCUS_ZONES[next])) return true;
    }
    return false;
  }, [focusZone]);

  useEffect(() => {
    const exitNativePage = (event: Event): void => {
      if (!(event instanceof CustomEvent) || typeof event.detail?.backward !== 'boolean') return;
      // The native page belongs to stage even if the last DOM focus was in
      // another zone. Compute directly; never briefly focus the stage tab.
      const origin = FOCUS_ZONES.indexOf('stage');
      const direction = event.detail.backward ? -1 : 1;
      for (let offset = 1; offset <= FOCUS_ZONES.length; offset += 1) {
        const next = (origin + direction * offset + FOCUS_ZONES.length * 2) % FOCUS_ZONES.length;
        if (focusZone(FOCUS_ZONES[next])) return;
      }
    };
    window.addEventListener(nativeFocusExitEvent, exitNativePage);
    return () => window.removeEventListener(nativeFocusExitEvent, exitNativePage);
  }, [focusZone]);

  useEffect(() => {
    if (typeof document === 'undefined') return undefined;
    const rememberFocus = (event: FocusEvent): void => {
      cancelPendingFocus();
      const focused = event.target;
      if (!(focused instanceof HTMLElement)) { publishFocusZone(null, 'focus'); return; }
      for (const zone of FOCUS_ZONES) {
        if (belongsToZone(focused, zone) && isVisible(focused)) {
          publishFocusZone(zone, 'focus');
          memory.current[zone] = focused;
          setActive(zone);
          return;
        }
      }
      publishFocusZone(null, 'focus');
    };
    const rememberInput = (event: Event): void => {
      cancelPendingFocus();
      const targetZone = focusZoneForTarget(event.target);
      const activeZone = focusZoneForTarget(document.activeElement);
      const previousZone = focusZoneSnapshot?.source === 'request' ? null : focusZoneSnapshot?.zone ?? null;
      publishFocusZone(targetZone ?? activeZone ?? previousZone, event.type === 'pointerdown' ? 'pointer' : 'keyboard');
    };
    const clearFocus = (): void => {
      cancelPendingFocus();
      publishFocusZone(null, 'focus');
    };
    document.addEventListener('focusin', rememberFocus);
    document.addEventListener('pointerdown', rememberInput, true);
    document.addEventListener('keydown', rememberInput, true);
    window.addEventListener('blur', clearFocus);
    return () => {
      document.removeEventListener('focusin', rememberFocus);
      document.removeEventListener('pointerdown', rememberInput, true);
      document.removeEventListener('keydown', rememberInput, true);
      window.removeEventListener('blur', clearFocus);
    };
  }, [cancelPendingFocus, setActive]);

  useEffect(() => {
    if (typeof document === 'undefined') return undefined;
    const handleKeyDown = (event: KeyboardEvent): void => {
      if (event.defaultPrevented || document.querySelector('[data-shell-mode="onboarding"]')) return;
      // Modal owns its focus trap; shell shortcuts cannot escape it.
      if (Array.from(document.querySelectorAll<HTMLElement>('[role="dialog"][aria-modal="true"],dialog[open]')).some(isVisible)) return;
      if (event.key === 'F6') { event.preventDefault(); focusNextZone(event.shiftKey); return; }
      if (event.key !== 'Tab') return;
      const zone = focusZoneForTarget(document.activeElement);
      const root = zone === null ? null : zoneRoot(zone);
      if (root !== null) wrapTabInRoot(event, root, isVisible);
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [focusNextZone]);

  useEffect(() => () => cancelPendingFocus(), [cancelPendingFocus]);

  useEffect(() => { setActive(activeZone); }, [activeZone, setActive]);

  return { activeZone, focusZone, focusNextZone, requestFocusZoneIntent };
}
