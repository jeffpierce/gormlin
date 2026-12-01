import { useSyncExternalStore } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const KEY = 'gormlin.artifacts.autoOpen';
const listeners = new Set<() => void>();

/** Whether a text/code/document artifact created in the live turn opens in the Board slot by itself. On unless the operator turned it off. */
export function getAutoOpen(): boolean {
  try { return typeof localStorage === 'undefined' || localStorage.getItem(KEY) !== 'off'; } catch { return true; }
}

export function setAutoOpen(on: boolean): void {
  try { localStorage.setItem(KEY, on ? 'on' : 'off'); } catch (cause) {
    reportActiveUIEvent({ level: 'warn', event: 'artifact.pref_save_failed', surface: 'shell', cause: cause instanceof Error ? cause.message || cause.name : 'storage_unavailable', fields: { pref: 'auto_open' } });
  }
  reportActiveUIEvent({ level: 'info', event: 'artifact.pref_changed', surface: 'shell', fields: { pref: 'auto_open', value: on } });
  listeners.forEach((listener) => listener());
}

export function useAutoOpen(): boolean {
  return useSyncExternalStore((listener) => { listeners.add(listener); return () => { listeners.delete(listener); }; }, getAutoOpen, () => true);
}
