/**
 * The one clock behind display text that ages on screen ("started 12m ago", an elapsed 0:42, a countdown). It never
 * reads host state; host state arrives by push. Every subscriber of one period shares one timer, the timer exists only
 * while that period has a subscriber and the window is visible, and a window that becomes visible again ticks once at
 * once so the text is current before the next period.
 */
export const SECOND_MS = 1_000;
export const MINUTE_MS = 60_000;

export type NowListener = (now: number) => void;

/** What the ticker needs from its surroundings; the page passes the window's clock and visibility. */
export interface TickerEnvironment {
  readonly now: () => number;
  readonly setInterval: (tick: () => void, periodMs: number) => unknown;
  readonly clearInterval: (handle: unknown) => void;
  readonly visible: () => boolean;
  /** Calls back when the window's visibility changes; returns the unsubscribe. */
  readonly onVisibility: (changed: () => void) => () => void;
}

interface Period { readonly listeners: Set<NowListener>; handle: unknown; armed: boolean }

export interface NowTicker {
  /** Calls listener with the time once per periodMs while the window is visible; returns the unsubscribe. */
  readonly subscribe: (periodMs: number, listener: NowListener) => () => void;
  /** Timers running now (one per subscribed period while visible). */
  readonly running: () => number;
}

export function createNowTicker(env: TickerEnvironment): NowTicker {
  const periods = new Map<number, Period>();
  let stopVisibility: (() => void) | undefined;
  const fire = (periodMs: number): void => {
    const period = periods.get(periodMs);
    if (period === undefined) return;
    const now = env.now();
    for (const listener of [...period.listeners]) listener(now);
  };
  const arm = (periodMs: number, period: Period): void => {
    if (period.armed || !env.visible()) return;
    period.handle = env.setInterval(() => fire(periodMs), periodMs);
    period.armed = true;
  };
  const disarm = (period: Period): void => {
    if (!period.armed) return;
    env.clearInterval(period.handle);
    period.handle = undefined;
    period.armed = false;
  };
  const visibilityChanged = (): void => {
    const visible = env.visible();
    for (const [periodMs, period] of periods) {
      if (!visible) disarm(period);
      else if (!period.armed) { fire(periodMs); arm(periodMs, period); }
    }
  };
  return {
    subscribe(periodMs, listener) {
      let period = periods.get(periodMs);
      if (period === undefined) { period = { listeners: new Set(), handle: undefined, armed: false }; periods.set(periodMs, period); }
      period.listeners.add(listener);
      stopVisibility ??= env.onVisibility(visibilityChanged);
      arm(periodMs, period);
      let subscribed = true;
      return () => {
        if (!subscribed) return;
        subscribed = false;
        const current = periods.get(periodMs);
        if (current === undefined) return;
        current.listeners.delete(listener);
        if (current.listeners.size === 0) { disarm(current); periods.delete(periodMs); }
        if (periods.size === 0) { stopVisibility?.(); stopVisibility = undefined; }
      };
    },
    running() {
      let count = 0;
      for (const period of periods.values()) if (period.armed) count += 1;
      return count;
    },
  };
}
