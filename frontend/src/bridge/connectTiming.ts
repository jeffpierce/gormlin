import type { HostClient } from './client';

/**
 * Where the time of one browser-view connection went, in ms from page start (performance.now()):
 * the attempt starting, the socket opening, HostReady arriving, the page's recovery starting (the app chunk
 * loaded and mounted), the active chat attached, and the browser painting it. One 'bridge.connect.timing' UI
 * event per attempt that reaches paint, so a slow phone connect is attributed to a step instead of one lump.
 */
type Marks = { epoch: number; connect?: number; socket_open?: number; host_ready?: number; recovery_start?: number; attach?: number; paint?: number };
let marks: Marks = { epoch: -1 };
let connections = 0;

const at = (): number => Math.round(performance.now());
function current(epoch: number): Marks {
  if (marks.epoch !== epoch) marks = { epoch };
  return marks;
}

export function markConnecting(epoch: number): void { connections += 1; marks = { epoch, connect: at() }; }
export function markSocketOpen(epoch: number): void { current(epoch).socket_open ??= at(); }
export function markHostReady(epoch: number): void { current(epoch).host_ready ??= at(); }
export function markRecoveryStart(epoch: number): void { current(epoch).recovery_start ??= at(); }
export function markAttached(epoch: number): void { current(epoch).attach ??= at(); }

/** Marks the paint and reports the attempt once. */
export function reportConnectTiming(client: Pick<HostClient, 'uiEvent'>, epoch: number): void {
  const m = current(epoch);
  if (m.paint !== undefined) return;
  m.paint = at();
  const dropped = (error: unknown) => console.warn('bridge.connect.timing.emit_failed', error instanceof Error ? error.message : 'unknown',
    'effect: connect timing not logged');
  const field = (value: number | undefined): number | null => value ?? null;
  try {
    void client.uiEvent({ level: 'info', event: 'bridge.connect.timing', surface: 'shell', fields: {
      epoch, connection: connections, connect_ms: field(m.connect), socket_open_ms: field(m.socket_open), host_ready_ms: field(m.host_ready),
      recovery_start_ms: field(m.recovery_start), attach_ms: field(m.attach), paint_ms: m.paint,
    } }).catch(dropped);
  } catch (error) { dropped(error); }
}
