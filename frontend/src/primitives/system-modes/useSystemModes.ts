import { useEffect, useState } from 'react';

/** Media queries shared by CSS and React consumers of system modes. */
export const FORCED_COLORS_QUERY = '(forced-colors: active)';
export const PREFERS_REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)';

export type SystemModes = Readonly<{
  forcedColors: boolean;
  reducedMotion: boolean;
}>;

const DEFAULT_SYSTEM_MODES: SystemModes = {
  forcedColors: false,
  reducedMotion: false,
};

function getMediaQueryList(query: string): MediaQueryList | null {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return null;
  }

  return window.matchMedia(query);
}

function readSystemModes(): SystemModes {
  const forcedColors = getMediaQueryList(FORCED_COLORS_QUERY);
  const reducedMotion = getMediaQueryList(PREFERS_REDUCED_MOTION_QUERY);

  return {
    forcedColors: forcedColors?.matches ?? DEFAULT_SYSTEM_MODES.forcedColors,
    reducedMotion: reducedMotion?.matches ?? DEFAULT_SYSTEM_MODES.reducedMotion,
  };
}

type MediaQueryListener = (event: MediaQueryListEvent) => void;

function subscribeToMediaQuery(
  query: MediaQueryList,
  listener: MediaQueryListener,
): () => void {
  if (typeof query.addEventListener === 'function') {
    query.addEventListener('change', listener);
    return () => query.removeEventListener('change', listener);
  }

  query.addListener(listener);
  return () => query.removeListener(listener);
}

/**
 * Reports forced-colors and reduced-motion preferences and follows changes
 * made while the app is open. When matchMedia is unavailable, the platform
 * default is preserved until a future environment can report a preference.
 */
export function useSystemModes(): SystemModes {
  const [modes, setModes] = useState<SystemModes>(readSystemModes);

  useEffect(() => {
    const forcedColors = getMediaQueryList(FORCED_COLORS_QUERY);
    const reducedMotion = getMediaQueryList(PREFERS_REDUCED_MOTION_QUERY);

    if (forcedColors === null || reducedMotion === null) {
      return undefined;
    }

    const update = (): void => {
      setModes({
        forcedColors: forcedColors.matches,
        reducedMotion: reducedMotion.matches,
      });
    };
    const listener: MediaQueryListener = () => update();

    update();
    const unsubscribeForcedColors = subscribeToMediaQuery(forcedColors, listener);
    const unsubscribeReducedMotion = subscribeToMediaQuery(reducedMotion, listener);

    return () => {
      unsubscribeForcedColors();
      unsubscribeReducedMotion();
    };
  }, []);

  return modes;
}

/** Convenience hook for consumers that only need forced-colors state. */
export function useForcedColors(): boolean {
  return useSystemModes().forcedColors;
}

/** Convenience hook for consumers that only need reduced-motion state. */
export function useReducedMotion(): boolean {
  return useSystemModes().reducedMotion;
}
