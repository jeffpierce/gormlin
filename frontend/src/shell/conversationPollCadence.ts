/**
 * Idle cadence for attached-conversation background sweeps.
 *
 * Each sweep costs three host reads (frames, notice list, model choice). A conversation that reported no change
 * backs off geometrically to a ceiling; any observed change, or a conversation becoming the selected one, returns it
 * to the base interval. The selected conversation stays responsive; unselected ones only feed background signals.
 * Explicit polls (after a send, stop, or sequence gap) bypass this and always run.
 */
export const SELECTED_POLL_BASE_MS = 1500;
export const SELECTED_POLL_MAX_MS = 10_000;
export const BACKGROUND_POLL_BASE_MS = 5000;
export const BACKGROUND_POLL_MAX_MS = 30_000;

type Seen = { lastAt: number; idle: number };

export class ConversationPollCadence {
  private readonly seen = new Map<string, Seen>();

  intervalMs(idle: number, selected: boolean): number {
    const base = selected ? SELECTED_POLL_BASE_MS : BACKGROUND_POLL_BASE_MS;
    const max = selected ? SELECTED_POLL_MAX_MS : BACKGROUND_POLL_MAX_MS;
    return Math.min(max, base * 2 ** Math.min(idle, 16));
  }

  due(id: string, selected: boolean, now: number): boolean {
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
