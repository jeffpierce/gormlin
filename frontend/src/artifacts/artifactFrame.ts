import { useEffect, useState } from 'react';

/**
 * The CEF shell blocks navigation in any frame whose name starts with this (shim_artifact_navigation.c) and tells the page which frame it
 * was with a `gormlin-artifact-navigation-blocked` CustomEvent whose detail.frame is that frame's name. Every artifact iframe gets its own
 * name, so a blocked link in one artifact is reported by that artifact only.
 */
export const ARTIFACT_FRAME_PREFIX = 'gormlin-artifact-preview-';
export const ARTIFACT_NAVIGATION_BLOCKED = 'gormlin-artifact-navigation-blocked';

export function newArtifactFrameName(): string {
  const bytes = new Uint8Array(8);
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') crypto.getRandomValues(bytes);
  else for (let i = 0; i < bytes.length; i += 1) bytes[i] = Math.floor(Math.random() * 256);
  return ARTIFACT_FRAME_PREFIX + Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

/** True only for a blocked-navigation event the shell addressed to this exact frame name. */
export function blockedForFrame(event: Event, name: string): boolean {
  const detail = (event as CustomEvent<{ frame?: unknown } | null>).detail;
  return typeof detail?.frame === 'string' && detail.frame === name;
}

/** A frame name that stays the same for the life of the iframe, and a note once the shell has blocked that frame from navigating. */
export function useArtifactFrame(fail: (cause: unknown) => string): { name: string; note: string } {
  const [name] = useState(newArtifactFrameName);
  const [note, setNote] = useState('');
  useEffect(() => {
    const onBlocked = (event: Event): void => {
      if (!blockedForFrame(event, name)) return;
      fail('navigation_blocked'); setNote('The artifact attempted to navigate away and was blocked.');
    };
    window.addEventListener(ARTIFACT_NAVIGATION_BLOCKED, onBlocked);
    return () => { window.removeEventListener(ARTIFACT_NAVIGATION_BLOCKED, onBlocked); };
  }, [fail, name]);
  return { name, note };
}
