import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import './RendererRecoveryNotice.css';

interface Recovery { readonly status: string; readonly count: number; readonly id: string }

const statusText: Record<string, string> = {
  out_of_memory: 'it ran out of memory', process_crashed: 'it crashed', process_was_killed: 'it was killed',
  abnormal_termination: 'it ended abnormally', launch_failed: 'it could not start', integrity_failure: 'an integrity check failed',
};

/** The host reloads this page when its renderer process dies and names the
 * cause in the reload address (cmd/gormlin/shell_renderer_recovery.go). */
function readRecovery(): Recovery | null {
  if (typeof window === 'undefined') return null;
  const params = new URLSearchParams(window.location.search);
  if (params.get('recovered') !== 'renderer') return null;
  const count = Number(params.get('count') ?? 1);
  return { status: params.get('status') ?? 'not_reported', count: Number.isSafeInteger(count) && count > 0 ? count : 1,
    id: (params.get('recovery_id') ?? '').slice(0, 64) };
}

export function RendererRecoveryNotice({ client }: { readonly client: HostClient }) {
  const [recovery, setRecovery] = useState<Recovery | null>(readRecovery);
  useEffect(() => {
    if (recovery === null) return;
    void client.uiEvent({ level: 'info', event: 'shell.renderer.recovery_notice_shown', surface: 'shell',
      operation_id: recovery.id || undefined, fields: { status: recovery.status, count: recovery.count } }).catch(() => undefined);
    // Shown once per reload; the event is not repeated on re-render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  if (recovery === null) return null;
  const cause = statusText[recovery.status] ?? `its process ended (${recovery.status.replace(/_/g, ' ')})`;
  return <div className="rendererRecoveryNotice" role="alert">
    <p><strong>Gormlin reloaded this window because {cause}.</strong>{' '}
      The host kept running, so your conversations and any turns in progress are intact. Text you had typed but not sent was lost.
      {recovery.count > 1 ? ` This has happened ${recovery.count} times in the last two minutes; Gormlin will close if it keeps happening.` : ''}
      {recovery.id ? ` Admin › Diagnostics lists it as operation ${recovery.id}.` : ''}</p>
    <button type="button" onClick={() => setRecovery(null)}>Dismiss</button>
  </div>;
}
