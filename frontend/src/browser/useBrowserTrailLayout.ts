import { useCallback, useEffect, useRef, useState } from 'react';

const STORAGE_KEY = 'gormlin.browser-trail-layout.v1';
const MIN_WIDTH = 180;
const MAX_WIDTH = 360;
const COLLAPSE_BELOW = 980;
// Four 44px navigation targets plus gaps, the address control, bookmark,
// menu and toolbar padding need more room than a 180px page remnant.
const MIN_PAGE_WIDTH = 480;
// Below this surface width the trail and a usable page cannot sit side by side: an
// unsaved layout starts collapsed, and an open trail takes the whole surface.
const NARROW_BELOW = MIN_WIDTH + MIN_PAGE_WIDTH;

interface SavedLayout { readonly collapsed: boolean; readonly width: number }

function boundedWidth(value: number, maximum = MAX_WIDTH): number {
  return Math.max(MIN_WIDTH, Math.min(maximum, Math.round(value)));
}

function readSaved(): SavedLayout | null {
  if (typeof window === 'undefined') return null;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === null) return null;
    const value = JSON.parse(raw) as Partial<SavedLayout>;
    if (typeof value.collapsed !== 'boolean' || typeof value.width !== 'number' || !Number.isFinite(value.width)) return null;
    return { collapsed: value.collapsed, width: boundedWidth(value.width) };
  } catch { return null; }
}

function writeSaved(value: SavedLayout): void {
  try { window.localStorage.setItem(STORAGE_KEY, JSON.stringify(value)); } catch { /* Layout remains usable when preference storage is unavailable. */ }
}

export interface BrowserTrailLayout {
  readonly surfaceRef: (node: HTMLDivElement | null) => void;
  readonly collapsed: boolean;
  readonly width: number;
  readonly maxWidth: number;
  readonly setCollapsed: (collapsed: boolean) => void;
  readonly setWidth: (width: number) => void;
  readonly commitWidth: (width: number) => void;
}

export function useBrowserTrailLayout(defaultCollapsed?: boolean, defaultWidth?: number | null): BrowserTrailLayout {
  const [savedPreference] = useState<SavedLayout | null>(readSaved);
  const saved = useRef<SavedLayout | null>(savedPreference);
  const [surfaceNode, setSurfaceNode] = useState<HTMLDivElement | null>(null);
  const [surfaceWidth, setSurfaceWidth] = useState(0);
  const [collapsed, setCollapsedState] = useState(saved.current?.collapsed ?? defaultCollapsed ?? false);
  const [width, setWidthState] = useState(saved.current?.width ?? boundedWidth(defaultWidth ?? MIN_WIDTH));
  const maxWidth = surfaceWidth > 0 ? Math.max(MIN_WIDTH, Math.min(MAX_WIDTH, surfaceWidth - MIN_PAGE_WIDTH)) : MAX_WIDTH;

  const surfaceRef = useCallback((node: HTMLDivElement | null) => setSurfaceNode(node), []);
  useEffect(() => {
    if (surfaceNode === null || typeof ResizeObserver === 'undefined') return undefined;
    const update = () => setSurfaceWidth(surfaceNode.clientWidth);
    update();
    const observer = new ResizeObserver(update);
    observer.observe(surfaceNode);
    return () => observer.disconnect();
  }, [surfaceNode]);
  useEffect(() => {
    if (saved.current !== null || surfaceWidth <= 0) return;
    // Defaults seed a layout with no saved operator choice. A default read
    // arriving after mount must never overwrite that saved choice.
    setCollapsedState(surfaceWidth < NARROW_BELOW ? true : defaultCollapsed ?? surfaceWidth < COLLAPSE_BELOW);
  }, [defaultCollapsed, surfaceWidth]);
  useEffect(() => {
    if (saved.current !== null || defaultWidth === null || defaultWidth === undefined) return;
    setWidthState(boundedWidth(defaultWidth, maxWidth));
  }, [defaultWidth, maxWidth]);

  const setCollapsed = useCallback((next: boolean) => {
    setCollapsedState(next);
    writeSaved({ collapsed: next, width });
    saved.current = { collapsed: next, width };
  }, [width]);
  const setWidth = useCallback((next: number) => {
    setWidthState(boundedWidth(next, maxWidth));
  }, [maxWidth]);
  const commitWidth = useCallback((next: number) => {
    const bounded = boundedWidth(next, maxWidth);
    setWidthState(bounded);
    writeSaved({ collapsed, width: bounded });
    saved.current = { collapsed, width: bounded };
  }, [collapsed, maxWidth]);

  const narrow = surfaceWidth > 0 && surfaceWidth < NARROW_BELOW;
  return { surfaceRef, collapsed, width: narrow ? surfaceWidth : Math.min(width, maxWidth), maxWidth, setCollapsed, setWidth, commitWidth };
}

export default useBrowserTrailLayout;
