import { useEffect, useSyncExternalStore } from 'react';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const KEY = 'gormlin.shell.text.v1';
export interface TextPreferences { readonly ui: number; readonly prose: number; readonly code: number; }
export const DEFAULT_TEXT_PREFERENCES: TextPreferences = { ui: 100, prose: 100, code: 100 };
const bounded = (value: unknown): number => typeof value === 'number' && Number.isFinite(value) ? Math.min(200, Math.max(50, value)) : 100;
function read(): TextPreferences {
  try {
    const raw = typeof window === 'undefined' ? null : window.localStorage.getItem(KEY);
    if (!raw) return DEFAULT_TEXT_PREFERENCES;
    const value = JSON.parse(raw) as Partial<TextPreferences>;
    return { ui: bounded(value.ui), prose: bounded(value.prose), code: bounded(value.code) };
  } catch {
    reportActiveUIEvent({ level: 'warn', event: 'shell.text.preference.read_failed', surface: 'shell' });
    return DEFAULT_TEXT_PREFERENCES;
  }
}
let current = read();
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener); }; };
export const useTextPreferences = (): TextPreferences => useSyncExternalStore(subscribe, () => current, () => DEFAULT_TEXT_PREFERENCES);
export function saveTextPreferences(value: TextPreferences): void {
  const next = { ui: bounded(value.ui), prose: bounded(value.prose), code: bounded(value.code) };
  window.localStorage.setItem(KEY, JSON.stringify(next));
  current = next;
  listeners.forEach((listener) => listener());
  recordDiagnosticMetadata('shell.text.preference.applied', next);
}
export function useTextSizing(): void {
  const preferences = useTextPreferences();
  useEffect(() => {
    const root = document.documentElement;
    root.style.setProperty('--ui-text-scale', String(preferences.ui / 100));
    root.style.setProperty('--chat-text-scale', String(preferences.prose / 100));
    root.style.setProperty('--code-text-scale', String(preferences.code / 100));
  }, [preferences]);
}
