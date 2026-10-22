import { useCallback, useEffect, useRef } from 'react';
import { ANNOUNCER_ASSERTIVE_ID, ANNOUNCER_POLITE_ID } from './Announcer';

export type AnnouncementLevel = 'polite' | 'assertive';

const REGION_ID_BY_LEVEL: Record<AnnouncementLevel, string> = {
  polite: ANNOUNCER_POLITE_ID,
  assertive: ANNOUNCER_ASSERTIVE_ID,
};

export interface UseAnnouncerResult {
  /**
   * Write `text` into the named live region. Clears the region first and
   * re-sets the text on the next animation frame so an identical string
   * still gets read a second time — a live region that already holds a
   * value does not re-announce it on a same-value write.
   *
   * level choice: assertive is for anything that changes what the operator
   * should do next (a hold fired, a task failed, a surface crashed).
   * Everything else — an agent finishing, a surface switching, settings
   * saved — is polite.
   */
  announce: (level: AnnouncementLevel, text: string, clearIfCurrent?: string) => void;
}

/**
 * Reads/writes the two live regions mounted by <Announcer />. Looked up by
 * DOM id rather than through React context so this hook has no dependency on
 * where in the tree <Announcer /> happens to be mounted, only that it is
 * mounted once, somewhere, before the first announce() call.
 *
 * Source: design/reference/gormlin-ui-redesign-2026-08-28/README.md:379-383
 * ("Announcing clears the text then re-sets it on the next frame so an
 * identical string still re-reads.").
 */
export function useAnnouncer(): UseAnnouncerResult {
  const frameRef = useRef<number | null>(null);
  const timeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (frameRef.current !== null && typeof cancelAnimationFrame === 'function') {
        cancelAnimationFrame(frameRef.current);
      }
      if (timeoutRef.current !== null) {
        clearTimeout(timeoutRef.current);
      }
    };
  }, []);

  const announce = useCallback((level: AnnouncementLevel, text: string, clearIfCurrent?: string) => {
    if (typeof document === 'undefined') return;

    const region = document.getElementById(REGION_ID_BY_LEVEL[level]);
    if (region === null) return;

    if (text === '' && clearIfCurrent !== undefined) {
      if (region.textContent === clearIfCurrent) region.textContent = '';
      return;
    }

    if (frameRef.current !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(frameRef.current);
      frameRef.current = null;
    }
    if (timeoutRef.current !== null) {
      clearTimeout(timeoutRef.current);
      timeoutRef.current = null;
    }

    // Clear-then-set: an unchanged string would not otherwise re-trigger AT.
    region.textContent = '';

    const setText = () => {
      region.textContent = text;
      frameRef.current = null;
      timeoutRef.current = null;
    };

    if (typeof requestAnimationFrame === 'function') {
      frameRef.current = requestAnimationFrame(setText);
    } else {
      timeoutRef.current = setTimeout(setText, 0);
    }
  }, []);

  return { announce };
}

export default useAnnouncer;
