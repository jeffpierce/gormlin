import type { ReadAdmissionEvent } from './readAdmission';
import type { UIEventInput } from './uiEventClient';

type Lane = 'background' | 'foreground';
type Counts = Record<ReadAdmissionEvent['reason'] | 'slow', number>;
interface Window {
  counts: Counts;
  last: ReadAdmissionEvent;
  highInflight: number;
  highWaiting: number;
  maxWait: number;
  maxAge: number;
  reportedFailures: Set<string>;
  slowReported: number;
}
// A read that waited longer than this for a slot in its own lane is worth one log line.
export const SLOW_WAIT_MS = 250;
// Slow waits reported one by one per lane window; further ones are counted in the window summary. Each report is itself a bridge write.
const SLOW_REPORTS_PER_WINDOW = 8;
const counts = (): Counts => ({ started: 0, completed: 0, expired: 0, unavailable: 0, slow: 0 });
const failed = (event: ReadAdmissionEvent): boolean => event.reason === 'expired' || event.reason === 'unavailable';
// A background poll that waited out its deadline is back-pressure: the panel keeps its last observed state and the next
// poll replaces it. A lost foreground read, or a host that cannot be reached, is a failure an operator acts on.
const actionable = (lane: Lane, reason: ReadAdmissionEvent['reason']): boolean =>
  lane === 'foreground' ? reason === 'expired' || reason === 'unavailable' : reason === 'unavailable';

/** Body-free admission observations. Aggregate routine traffic so diagnostics
 * cannot reproduce the read flood; retain the first exact refusal per window. */
export function createReadAdmissionDiagnostics(report: (event: UIEventInput) => void,
  hostState: () => string): (lane: Lane, event: ReadAdmissionEvent) => void {
  const windows = new Map<Lane, Window>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = (): void => {
    timer = undefined;
    for (const [lane, window] of windows) {
      const refused = window.counts.expired + window.counts.unavailable;
      // A clean window posts nothing: the host's poll debug module already records each read, and a summary event
      // every 5 s per lane was itself a steady bridge write on an idle window.
      if (refused === 0 && window.counts.slow === 0) continue;
      // Only an actionable refusal is a warning; slow waits and background back-pressure are info.
      report({ level: refused > 0 && (lane === 'foreground' || window.counts.unavailable > 0) ? 'warn' : 'info', event: 'bridge.read_admission.summary', surface: 'shell', fields: {
        lane, ...window.counts, high_inflight: window.highInflight, high_waiting: window.highWaiting,
        max_wait_ms: window.maxWait, max_age_ms: window.maxAge, host_state: hostState(),
        last_schema: window.last.schema, last_correlation_id: window.last.correlation_id,
      } });
    }
    windows.clear();
  };
  return (lane, event): void => {
    let window = windows.get(lane);
    if (!window) {
      window = { counts: counts(), last: event, highInflight: 0, highWaiting: 0,
        maxWait: 0, maxAge: 0, reportedFailures: new Set(), slowReported: 0 };
      windows.set(lane, window);
    }
    window.counts[event.reason] += 1;
    window.last = event;
    window.highInflight = Math.max(window.highInflight, event.inflight);
    window.highWaiting = Math.max(window.highWaiting, event.waiting);
    window.maxWait = Math.max(window.maxWait, event.wait_ms);
    window.maxAge = Math.max(window.maxAge, event.age_ms);
    // The only way a read waits is that its own lane already holds max_inflight reads: say so, with how long.
    if (event.reason === 'started' && event.wait_ms > SLOW_WAIT_MS) {
      window.counts.slow += 1;
      if (window.slowReported < SLOW_REPORTS_PER_WINDOW) {
        window.slowReported += 1;
        report({ level: 'info', event: 'bridge.read_admission.waited', surface: 'shell', cause: 'lane_full',
          fields: { lane, schema: event.schema, waited_ms: event.wait_ms, read_correlation_id: event.correlation_id,
            inflight: event.inflight, waiting: event.waiting, max_inflight: event.max_inflight, host_state: hostState() } });
      }
    }
    if (failed(event) && !window.reportedFailures.has(event.reason)) {
      window.reportedFailures.add(event.reason);
      report({ level: actionable(lane, event.reason) ? 'warn' : 'info', event: 'bridge.read_admission.refused', surface: 'shell', cause: event.reason,
        fields: { lane, schema: event.schema, read_correlation_id: event.correlation_id, reason: event.reason,
          inflight: event.inflight, waiting: event.waiting, max_inflight: event.max_inflight,
          age_ms: event.age_ms, wait_ms: event.wait_ms, host_state: hostState() } });
    }
    if (timer === undefined) timer = setTimeout(flush, 5000);
  };
}
