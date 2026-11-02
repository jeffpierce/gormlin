import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';

export type TimingKind = 'interval' | 'cron';
export type HeartbeatTiming = { readonly interval_seconds: number } | { readonly cron: string };

export const CRON_SHAPE = 'minute hour day-of-month month day-of-week, e.g. "30 9 * * 1-5" (weekdays 09:30 local time); day-of-week 0-6, 0 = Sunday';

// One boundary: the form yields exactly one of interval_seconds or cron, or the
// message to show. The host validates the expression itself and its message is shown as-is.
export function timingFromForm(kind: TimingKind, intervalMinutes: string, cron: string): HeartbeatTiming | string {
  if (kind === 'cron') {
    const expr = cron.trim();
    return expr ? { cron: expr } : `Enter a cron expression: ${CRON_SHAPE}.`;
  }
  const seconds = Number(intervalMinutes) * 60;
  return Number.isSafeInteger(seconds) && seconds >= 30 && seconds <= 31536000 ? { interval_seconds: seconds } : 'Enter an interval from 0.5 to 525600 minutes.';
}

export const timingKindOf = (s: Pick<HeartbeatSchedule, 'cron'>): TimingKind => (s.cron ? 'cron' : 'interval');

export const timingLabel = (s: Pick<HeartbeatSchedule, 'cron' | 'interval_seconds'>): string =>
  s.cron ? `Cron ${s.cron} (local time)` : `Every ${(s.interval_seconds ?? 0) / 60} minutes`;
