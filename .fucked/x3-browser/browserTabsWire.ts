import type { BrowserBookmarkPayload, BrowserTabPayload } from '../bridge/schemas';

function isRecord(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null; }

/** The page zoom the host last applied. receipt_id changes with every step. */
export interface BrowserPageZoomPayload { readonly receipt_id: string; readonly percent: number }

export function readTabList(value: unknown): BrowserTabPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).filter((tab) => typeof tab.id === 'string' && typeof tab.url === 'string' && typeof tab.title === 'string' && typeof tab.loading === 'boolean' && typeof tab.pinned === 'boolean').map((tab) => ({
    id: tab.id as string, url: tab.url as string, title: tab.title as string, loading: tab.loading as boolean, pinned: tab.pinned as boolean,
    ...(typeof tab.favicon_url === 'string' && tab.favicon_url.startsWith('data:image/') ? { favicon_url: tab.favicon_url } : {}),
  }));
}

export function readBookmarks(value: unknown): BrowserBookmarkPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).filter((entry) => typeof entry.id === 'string' && typeof entry.url === 'string' && typeof entry.title === 'string' && typeof entry.created_at === 'string').map((entry) => ({ id: entry.id as string, url: entry.url as string, title: entry.title as string, created_at: entry.created_at as string }));
}

export function readPageZoom(value: unknown): BrowserPageZoomPayload | null {
  if (!isRecord(value) || typeof value.receipt_id !== 'string' || value.receipt_id === '' || !Number.isInteger(value.percent)) return null;
  return { receipt_id: value.receipt_id, percent: value.percent as number };
}
