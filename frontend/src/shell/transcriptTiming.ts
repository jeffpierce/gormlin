// Pure time and duration text for transcript rows. No React, no clock reads:
// callers pass the instants the host stamped on its frames. The one clock read is
// `nowMs`, which only decides whether a row's day is today.

const valid = (iso: string | undefined): iso is string => iso !== undefined && iso !== '' && Number.isFinite(Date.parse(iso));

const DAY_MS = 86_400_000;
const startOfDay = (d: Date): number => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

/** "" for today; "Mon" for the last six days; "Nov 14" (with the year when it is another year) for older or future days. */
function dayLabel(at: Date, now: Date): string {
  const days = Math.round((startOfDay(now) - startOfDay(at)) / DAY_MS);
  if (days === 0) return '';
  if (days >= 1 && days < 7) return at.toLocaleDateString([], { weekday: 'short' });
  return at.toLocaleDateString([], at.getFullYear() === now.getFullYear() ? { month: 'short', day: 'numeric' } : { year: 'numeric', month: 'short', day: 'numeric' });
}

/** Local clock time, compact, led by the day when it is not today ("Mon 14:03"). Tool rows ask for seconds so a slow call can be eyeballed. */
export function formatClock(iso: string | undefined, seconds = false, nowMs: number = Date.now()): string {
  if (!valid(iso)) return '';
  const at = new Date(iso);
  const time = at.toLocaleTimeString([], seconds
    ? { hour: 'numeric', minute: '2-digit', second: '2-digit' } : { hour: '2-digit', minute: '2-digit' });
  const day = dayLabel(at, new Date(nowMs));
  return day === '' ? time : `${day} ${time}`;
}

/** The full local date and time, for hover text and the spoken label. */
export function formatFullDate(iso: string | undefined): string {
  if (!valid(iso)) return '';
  return new Date(iso).toLocaleString([], { dateStyle: 'full', timeStyle: 'medium' });
}

/** Milliseconds from one stamped instant to another; undefined unless both parse and the span is not negative. */
export function elapsedBetween(from: string | undefined, to: string | undefined): number | undefined {
  if (!valid(from) || !valid(to)) return undefined;
  const ms = Date.parse(to) - Date.parse(from);
  return ms >= 0 ? ms : undefined;
}

/** "850ms", "3.2s", "1m 12s", "1h 02m". `wholeSeconds` drops the sub-second part (the live counter ticks once a second). */
export function formatDuration(ms: number | undefined, wholeSeconds = false): string {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return '';
  if (!wholeSeconds && ms < 1000) return `${Math.round(ms)}ms`;
  const total = Math.floor(ms / 1000);
  if (total < 60) return wholeSeconds ? `${total}s` : `${(ms / 1000).toFixed(1)}s`;
  const minutes = Math.floor(total / 60);
  if (minutes < 60) return `${minutes}m ${String(total % 60).padStart(2, '0')}s`;
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, '0')}m`;
}

/** The same span in words, for screen readers: "3.2 seconds", "1 minute 12 seconds". */
export function spokenDuration(ms: number | undefined): string {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return '';
  if (ms < 1000) return `${Math.round(ms)} milliseconds`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} seconds`;
  const total = Math.floor(ms / 1000);
  const hours = Math.floor(total / 3600); const minutes = Math.floor((total % 3600) / 60); const seconds = total % 60;
  const part = (n: number, unit: string) => (n === 0 ? '' : `${n} ${unit}${n === 1 ? '' : 's'}`);
  return [part(hours, 'hour'), part(minutes, 'minute'), hours === 0 ? part(seconds, 'second') : ''].filter(Boolean).join(' ');
}
