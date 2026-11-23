import type { ReadAdmissionEvent } from './readAdmission';
import type { UIEventInput } from './uiEventClient';

type Lane = 'background' | 'foreground';
type Counts = Record<ReadAdmissionEvent['reason'], number>;
interface Window {
  counts: Counts;
  last: ReadAdmissionEvent;
  highInflight: number;
  highWaiting: number;
  maxWait: number;
  maxAge: number;
  reportedFailures: Set<string>;
  bypassReported: boolean;
}
const counts = (): Counts => ({ queued: 0, parked: 0, started: 0, completed: 0, queue_full: 0, expired: 0, unavailable: 0, gate_bypassed: 0 });
const failed = (event: ReadAdmissionEvent): boolean => ['queue_full', 'expired', 'unavailable'].includes(event.reason);
// A background poll that waited too long is back-pressure: the panel keeps its last observed state and the next
// poll replaces it. A lost foreground read, or a host that cannot be reached, is a failure an operator acts on.
const actionable = (lane: Lane, reason: ReadAdmissionEvent['reason']): boolean =>
  lane === 'foreground' ? ['queue_full', 'expired', 'unavailable'].includes(reason) : reason === 'unavailable';

/** Body-free admission observations. Aggregate routine traffic so diagnostics
 * cannot reproduce the read flood; retain the first exact refusal per window. */
export function createReadAdmissionDiagnostics(report: (event: UIEventInput) => void,
  hostState: () => string): (lane: Lane, event: ReadAdmissionEvent) => void {
  const windows = new Map<Lane, Window>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = (): void => {
    timer = undefined;
    for (const [lane, window] of windows) {
      const errors = lane === 'foreground' ? window.counts.queue_full + window.counts.expired + window.counts.unavailable
        : window.counts.unavailable;
      const refused = window.counts.queue_full + window.counts.expired + window.counts.unavailable;
      // A clean window posts nothing: the host's poll debug module already records each read, and a summary event
      // every 5 s per lane was itself a steady bridge write on an idle window.
      if (refused === 0 && window.counts.parked === 0) continue;
      // Only an actionable refusal is a warning; background back-pressure is info.
      report({ level: errors > 0 ? 'warn' : 'info', event: 'bridge.read_admission.summary', surface: 'shell', fields: {
        lane, ...window.counts, high_inflight: window.highInflight, high_waiting: window.highWaiting,
        max_wait_ms: window.maxWait, max_age_ms: window.maxAge, host_state: hostState(),
        last_schema: window.last.schema, last_correlation_id: window.last.correlation_id,
        dispatch_gate: window.last.dispatch_gate,
      } });
    }
    windows.clear();
  };
  return (lane, event): void => {
    let window = windows.get(lane);
    if (!window) {
      window = { counts: counts(), last: event, highInflight: 0, highWaiting: 0,
        maxWait: 0, maxAge: 0, reportedFailures: new Set(), bypassReported: false };
      windows.set(lane, window);
    }
    window.counts[event.reason] += 1;
    window.last = event;
    window.highInflight = Math.max(window.highInflight, event.inflight);
    window.highWaiting = Math.max(window.highWaiting, event.waiting);
    window.maxWait = Math.max(window.maxWait, event.wait_ms);
    window.maxAge = Math.max(window.maxAge, event.age_ms);
    // A background read that waited out the foreground gate and started anyway: first one per window is its own event, the rest are counted.
    if (event.reason === 'gate_bypassed' && !window.bypassReported) {
      window.bypassReported = true;
      report({ level: 'info', event: 'bridge.read_admission.gate_bypassed', surface: 'shell', cause: 'foreground_gate_held',
        fields: { lane, schema: event.schema, read_correlation_id: event.correlation_id, reason: event.reason,
          inflight: event.inflight, waiting: event.waiting, max_inflight: event.max_inflight, max_waiting: event.max_waiting,
          age_ms: event.age_ms, wait_ms: event.wait_ms, blocked_by: event.blocked_by, dispatch_gate: event.dispatch_gate, host_state: hostState() } });
    }
    if (failed(event) && !window.reportedFailures.has(event.reason)) {
      window.reportedFailures.add(event.reason);
      report({ level: actionable(lane, event.reason) ? 'warn' : 'info', event: 'bridge.read_admission.refused', surface: 'shell', cause: event.reason,
        fields: { lane, schema: event.schema, read_correlation_id: event.correlation_id, reason: event.reason,
          inflight: event.inflight, waiting: event.waiting, max_inflight: event.max_inflight, max_waiting: event.max_waiting,
          age_ms: event.age_ms, wait_ms: event.wait_ms, dispatch_gate: event.dispatch_gate, host_state: hostState() } });
    }
    if (timer === undefined) timer = setTimeout(flush, 5000);
  };
}
