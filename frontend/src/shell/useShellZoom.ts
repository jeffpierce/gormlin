import { useCallback, useEffect, useRef } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ShellZoomAction, ShellZoomReply } from '../bridge/generated/nativeZoom.gen';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { browserHasFocus, zoomChord } from '../browser/browserFocus';

const STORAGE_KEY = 'gormlin.shell.zoom.v1';
type Announce = (level: 'polite' | 'assertive', message: string) => void;
type Source = 'startup' | 'keyboard';

function readPreference(): { kind: 'missing' | 'valid' | 'malformed' | 'unavailable'; level?: number } {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === null) return { kind: 'missing' };
    const value = JSON.parse(raw) as Record<string, unknown>;
    if (value === null || typeof value !== 'object' || Array.isArray(value)
      || Object.keys(value).some((key) => key !== 'version' && key !== 'level')
      || value.version !== 1 || typeof value.level !== 'number' || !Number.isFinite(value.level)) return { kind: 'malformed' };
    return { kind: 'valid', level: value.level };
  } catch { return { kind: 'unavailable' }; }
}

function persistLevel(level: number): void {
  window.localStorage.setItem(STORAGE_KEY, JSON.stringify({ version: 1, level }));
}

function causeCode(error: unknown): string {
  const value = error as { code?: unknown } | null;
  return value && typeof value.code === 'string' && /^[A-Z0-9_-]{1,64}$/.test(value.code) ? value.code : 'unclassified';
}

export function useShellZoom(client: Pick<HostClient, 'shellZoom'>, ready: HostReady | null, announce: Announce): void {
  const queue = useRef<Promise<void>>(Promise.resolve());
  const restored = useRef(false);
  const announceRef = useRef(announce); announceRef.current = announce;

  const enqueue = useCallback((action: ShellZoomAction, source: Source, level?: number): Promise<ShellZoomReply> => {
    const run = queue.current.then(async () => {
      const reply = await client.shellZoom({ action, ...(level === undefined ? {} : { level }) });
      recordDiagnosticMetadata('shell.zoom.reply', { action, source, outcome: reply.outcome, level: reply.level,
        default_level: reply.default_level, factor: reply.factor, projection_epoch: reply.projection_epoch });
      window.dispatchEvent(new CustomEvent('gormlin:stage-remeasure', { detail: { zoom: reply.factor, epoch: reply.projection_epoch } }));
      if (source === 'keyboard') {
        let saved = true;
        try { persistLevel(reply.level); }
        catch {
          saved = false;
          reportActiveUIEvent({ level: 'warn', event: 'shell.zoom.preference.save_failed', surface: 'shell', fields: { action } });
        }
        const percent = Math.round(reply.factor * 100);
        announceRef.current(saved ? 'polite' : 'assertive', saved
          ? `App zoom is ${percent}%.` : `App zoom changed to ${percent}%, but its preference could not be saved.`);
      }
      return reply;
    });
    queue.current = run.then(() => undefined, () => undefined);
    return run;
  }, [client]);

  useEffect(() => {
    if (ready === null || restored.current || typeof window === 'undefined') return;
    restored.current = true;
    const preference = readPreference();
    reportActiveUIEvent({ level: preference.kind === 'malformed' || preference.kind === 'unavailable' ? 'warn' : 'debug',
      event: 'shell.zoom.preference.read', surface: 'shell', fields: { state: preference.kind } });
    if (preference.kind === 'valid') {
      void enqueue('restore', 'startup', preference.level).catch((error: unknown) => {
        reportActiveUIEvent({ level: 'warn', event: 'shell.zoom.restore.failed', surface: 'shell', cause: causeCode(error) });
        announceRef.current('assertive', 'Saved app zoom could not be restored by the native host.');
      });
      return;
    }
    if (preference.kind === 'malformed' || preference.kind === 'unavailable') {
      announceRef.current('assertive', 'Saved app zoom could not be read; native zoom was left unchanged.');
    }
    void enqueue('observe', 'startup').catch((error: unknown) => {
      reportActiveUIEvent({ level: 'warn', event: 'shell.zoom.observe.failed', surface: 'shell', cause: causeCode(error) });
      announceRef.current('assertive', 'Native app zoom could not be observed.');
    });
  }, [enqueue, ready]);

  useEffect(() => {
    if (ready === null || typeof window === 'undefined') return;
    const onKeyDown = (event: KeyboardEvent): void => {
      // With focus in the browser chrome the same keys zoom the page (useBrowserShortcuts), not the app.
      if (browserHasFocus()) return;
      const action = zoomChord(event);
      if (action === null) return;
      event.preventDefault();
      void enqueue(action, 'keyboard').catch((error: unknown) => {
        reportActiveUIEvent({ level: 'warn', event: 'shell.zoom.command.failed', surface: 'shell', cause: causeCode(error), fields: { action } });
        announceRef.current('assertive', 'The native host did not confirm the app zoom change.');
      });
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [enqueue, ready]);
}
