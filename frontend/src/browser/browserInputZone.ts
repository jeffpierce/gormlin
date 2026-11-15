import { useEffect, useLayoutEffect, useRef, type MutableRefObject } from 'react';
import { pageHostClient } from '../bridge/client';
import { SchemaBrowserPageActivated } from '../bridge/generated/browser.gen';
import { clearFocusZoneIntent, getFocusZoneSnapshot, subscribeFocusZoneSnapshot, type FocusZone, type FocusZoneSnapshot } from '../shell/useFocusZones';

/** Where the operator's last input went: the browser surface, another part of the shell, or outside this document. */
export type InputZone = 'browser' | 'shell' | 'elsewhere';

const BROWSER_SURFACE = '.browser-surface, .stage__panel--browser';
const PAGE_PERMISSION_PROMPT = '[data-page-permission-prompt-id]';

export interface PermissionFocusOwnership {
  readonly zone: MutableRefObject<InputZone>;
  readonly focusedPromptId: MutableRefObject<string | null>;
}

function zoneFromElement(target: EventTarget | null): InputZone | undefined {
  if (!(target instanceof Element) || target === document.body || target === document.documentElement) return undefined;
  return target.closest(BROWSER_SURFACE) !== null ? 'browser' : 'shell';
}

function zoneForFocusZone(focusZone: FocusZone | null): InputZone | undefined {
  return focusZone === null ? undefined : focusZone === 'stage' ? 'browser' : 'shell';
}

function zoneFromSnapshot(snapshot: FocusZoneSnapshot | null): InputZone | undefined {
  return zoneForFocusZone(snapshot?.zone ?? null);
}

function promptIdFromElement(target: EventTarget | null): string | null {
  if (!(target instanceof Element)) return null;
  return target.closest<HTMLElement>(PAGE_PERMISSION_PROMPT)?.dataset.pagePermissionPromptId ?? null;
}

function initialInputZone(snapshot: FocusZoneSnapshot | null): InputZone {
  const actual = zoneFromElement(document.activeElement);
  if (snapshot && snapshot.source !== 'focus') return zoneFromSnapshot(snapshot) ?? actual ?? 'elsewhere';
  return actual ?? zoneFromSnapshot(snapshot) ?? 'elsewhere';
}

/** Current browser-shell input ownership, including queued shell focus intent. */
export function usePermissionFocusOwnership(): PermissionFocusOwnership {
  const zone = useRef<InputZone>(initialInputZone(getFocusZoneSnapshot()));
  const focusedPromptId = useRef<string | null>(promptIdFromElement(document.activeElement));
  useLayoutEffect(() => {
    const applySnapshot = (snapshot: FocusZoneSnapshot | null): void => {
      const actual = zoneFromElement(document.activeElement);
      if (snapshot?.source === 'request') {
        zone.current = zoneFromSnapshot(snapshot) ?? actual ?? 'elsewhere';
        focusedPromptId.current = null;
      } else if (snapshot?.zone !== null && snapshot?.zone !== undefined) {
        zone.current = zoneFromSnapshot(snapshot) ?? actual ?? 'elsewhere';
      } else if (snapshot?.source === 'focus' || snapshot === null) {
        zone.current = document.hasFocus() ? actual ?? 'elsewhere' : 'elsewhere';
      }
    };
    const stopSnapshots = subscribeFocusZoneSnapshot(applySnapshot);
    const onFocusIn = (event: FocusEvent): void => {
      const target = event.target;
      const nextZone = zoneFromElement(target);
      if (nextZone !== undefined) zone.current = nextZone;
      focusedPromptId.current = promptIdFromElement(target);
    };
    const onInput = (event: Event): void => {
      const target = event.target;
      const nextZone = zoneFromElement(target) ?? zoneFromElement(document.activeElement);
      if (nextZone !== undefined) zone.current = nextZone;
      const targetPromptId = promptIdFromElement(target);
      const activePromptId = promptIdFromElement(document.activeElement);
      if (event.type === 'pointerdown') {
        // Pointer intent outside a prompt supersedes its focus ownership even
        // when the clicked browser control does not itself receive focus.
        focusedPromptId.current = targetPromptId === null ? null : activePromptId;
        return;
      }
      const promptId = targetPromptId ?? activePromptId;
      const leavesPrompt = event instanceof KeyboardEvent && promptId !== null
        && (event.key === 'Tab' || event.key === 'Escape' || event.ctrlKey || event.metaKey || event.altKey);
      focusedPromptId.current = leavesPrompt ? null : promptId;
    };
    const onBlur = (): void => { zone.current = 'elsewhere'; focusedPromptId.current = null; };
    const onWindowFocus = (): void => {
      const snapshot = getFocusZoneSnapshot();
      if (snapshot?.source === 'request') { applySnapshot(snapshot); return; }
      const active = document.activeElement;
      zone.current = zoneFromElement(active) ?? zoneFromSnapshot(snapshot) ?? 'elsewhere';
      focusedPromptId.current = promptIdFromElement(active);
    };
    const onPageActivated = (): void => {
      clearFocusZoneIntent();
      zone.current = 'elsewhere';
      focusedPromptId.current = null;
    };
    document.addEventListener('focusin', onFocusIn, true);
    document.addEventListener('pointerdown', onInput, true);
    document.addEventListener('keydown', onInput, true);
    window.addEventListener('blur', onBlur);
    window.addEventListener('focus', onWindowFocus);
    const stopEvents = pageHostClient().subscribeEvents((event) => {
      if (event.schema_version === SchemaBrowserPageActivated) onPageActivated();
    });
    return () => {
      stopSnapshots();
      document.removeEventListener('focusin', onFocusIn, true);
      document.removeEventListener('pointerdown', onInput, true);
      document.removeEventListener('keydown', onInput, true);
      window.removeEventListener('blur', onBlur);
      window.removeEventListener('focus', onWindowFocus);
      stopEvents();
    };
  }, []);
  return { zone, focusedPromptId };
}

/**
 * Tracks the zone of the operator's last input while the Browser stage is mounted.
 * A pointer-down or key in the shell names its zone; a key on the document body
 * changes nothing (a click on blank chrome leaves focus there). The web page is
 * its own native window, so a click in it reaches the shell only as the host's
 * page-activated event or as this window losing focus; both read as elsewhere.
 */
export function useLastInputZone(): MutableRefObject<InputZone> {
  const zone = useRef<InputZone>('elsewhere');
  useEffect(() => {
    const onInput = (event: Event): void => {
      const target = event.target;
      if (!(target instanceof Element) || target === document.body || target === document.documentElement) return;
      zone.current = target.closest(BROWSER_SURFACE) !== null ? 'browser' : 'shell';
    };
    const onElsewhere = (): void => { zone.current = 'elsewhere'; };
    document.addEventListener('pointerdown', onInput, true);
    document.addEventListener('keydown', onInput, true);
    window.addEventListener('blur', onElsewhere);
    const stopEvents = pageHostClient().subscribeEvents((event) => {
      if (event.schema_version === SchemaBrowserPageActivated) onElsewhere();
    });
    return () => {
      document.removeEventListener('pointerdown', onInput, true);
      document.removeEventListener('keydown', onInput, true);
      window.removeEventListener('blur', onElsewhere);
      stopEvents();
    };
  }, []);
  return zone;
}
