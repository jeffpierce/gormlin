import { isBrowserView } from '../bridge/browserRuntime';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/*
 * The host's clock as this page sees it. Row times and the turn/tool "started" instants are stamped by the host; a live
 * counter is "now minus start", so "now" has to be the host's now. On the desktop the page and the host share one clock.
 * A phone or other browser view may not, so it asks the host once: the Date header of a same-origin request to the host's
 * own listener is the host's wall clock (whole seconds, so the midpoint of the request plus half a second is the estimate).
 * Offsets under SMALL_MS are noise at that resolution and are not applied.
 */

const SMALL_MS = 2000;
const REFRESH_MS = 10 * 60_000;
let offsetMs = 0;
let measuredAt = 0;
let inflight: Promise<void> | undefined;

/** The host's current time, in the viewer's epoch milliseconds. */
export function hostNow(): number { return Date.now() + offsetMs; }

/** Measures the host-minus-viewer offset if this is a browser view and the last reading is old. Never throws; a failure is logged and the offset stays as it was. */
export function ensureHostClock(): Promise<void> {
  if (!isBrowserView() || (measuredAt !== 0 && Date.now() - measuredAt < REFRESH_MS)) return Promise.resolve();
  inflight ??= measure().finally(() => { inflight = undefined; });
  return inflight;
}

async function measure(): Promise<void> {
  const sent = Date.now();
  try {
    const response = await fetch('/', { method: 'HEAD', cache: 'no-store' });
    const received = Date.now();
    const header = response.headers.get('Date');
    const hostMs = header === null ? NaN : Date.parse(header);
    if (!Number.isFinite(hostMs)) throw new Error(`no usable Date header (status ${response.status})`);
    const raw = hostMs + 500 - (sent + received) / 2;
    offsetMs = Math.abs(raw) < SMALL_MS ? 0 : Math.round(raw);
    measuredAt = received;
    reportActiveUIEvent({ level: 'debug', event: 'transcript.host_clock', surface: 'shell',
      fields: { source: 'http_date_header', raw_offset_ms: Math.round(raw), applied_offset_ms: offsetMs, rtt_ms: received - sent } });
  } catch (error) {
    measuredAt = Date.now(); // do not retry on every counter; the next try is after REFRESH_MS
    reportActiveUIEvent({ level: 'warn', event: 'transcript.host_clock_failed', surface: 'shell',
      cause: error instanceof Error ? `${error.name}: ${error.message}` : String(error), fields: { applied_offset_ms: offsetMs } });
  }
}
