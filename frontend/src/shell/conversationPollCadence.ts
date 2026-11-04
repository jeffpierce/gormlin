/**
 * Idle cadence for attached-conversation background sweeps.
 *
 * Each sweep costs three host reads (frames, notice list, model choice). The selected conversation always polls at
 * the fixed base interval so the open chat never lags an unsolicited reply. An unselected conversation that reported
 * no change backs off geometrically to a ceiling; any observed change, or its becoming selected, returns it to the
 * base interval. Explicit polls (after a send, stop, or sequence gap) bypass this and always run.
 */
import { backoffMs } from '../bridge/idleBackoff';

export const SELECTED_POLL_MS = 1500;
export const BACKGROUND_POLL_BASE_MS = 5000;
export const BACKGROUND_POLL_MAX_MS = 30_000;

type Seen = { lastAt: number; idle: number };

export class ConversationPollCadence {
  private readonly seen = new Map<string, Seen>();

  intervalMs(idle: number, selected: boolean): number {
    return selected ? SELECTED_POLL_MS : backoffMs(BACKGROUND_POLL_BASE_MS, BACKGROUND_POLL_MAX_MS, idle);
  }

  due(id: string, selected: boolean, now: number): boolean {
    // The journal tick is the selected conversation's 1.5 s cadence. Comparing against the time the previous sweep
    // finished would skip every other tick (the sweep takes time), which made the real cadence 3 s.
    if (selected) return true;
    const seen = this.seen.get(id);
    return seen === undefined || now - seen.lastAt >= this.intervalMs(seen.idle, selected);
  }

  record(id: string, changed: boolean, now: number): void {
    const seen = this.seen.get(id);
    this.seen.set(id, { lastAt: now, idle: changed || seen === undefined ? 0 : seen.idle + 1 });
  }

  /** Drop conversations that are no longer attached. */
  retain(ids: ReadonlySet<string>): void {
    for (const id of this.seen.keys()) if (!ids.has(id)) this.seen.delete(id);
  }
}
