/**
 * Idle backoff for a repeated read: the delay doubles from baseMs to maxMs for each consecutive
 * reply that carries the same signature, and returns to baseMs when the signature changes or
 * reset() is called (an explicit refresh or mutation). The signature is whatever revision or
 * identity the reply already carries; nothing is hashed or derived from reply bodies.
 */
export function backoffMs(baseMs: number, maxMs: number, idle: number): number {
  return Math.min(maxMs, baseMs * 2 ** Math.min(idle, 16));
}

export class IdleBackoff {
  private idle = 0;
  private last: string | undefined;

  constructor(private readonly baseMs: number, private readonly maxMs: number) {}

  observe(signature: string | number): void {
    const next = String(signature);
    this.idle = next === this.last ? this.idle + 1 : 0;
    this.last = next;
  }

  reset(): void { this.idle = 0; this.last = undefined; }

  delayMs(): number { return backoffMs(this.baseMs, this.maxMs, this.idle); }
}

// Fields stamped by the host at read time; they change on every read without the state changing.
const READ_STAMPS = new Set(['observed_at', 'generated_at', 'checked_at', 'sampled_at', 'as_of']);

/** Observe a decoded reply by structural equality, ignoring read-time stamps. Replies that carry a revision should pass it to observe(). */
export function observeReply(backoff: IdleBackoff, reply: unknown): void {
  let signature = '';
  try { signature = JSON.stringify(reply, (key, value) => READ_STAMPS.has(key) ? undefined : value) ?? ''; } catch { signature = String(Math.random()); }
  backoff.observe(signature);
}

/**
 * Self-rescheduling replacement for setInterval: each run is followed by a wait of backoff.delayMs(), which
 * grows while the reads it observes are unchanged. Returns the cleanup.
 */
export function scheduleIdle(backoff: IdleBackoff, run: () => void): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined; let stopped = false;
  const again = (): void => { timer = setTimeout(() => { if (stopped) return; run(); again(); }, backoff.delayMs()); };
  again();
  return () => { stopped = true; if (timer !== undefined) clearTimeout(timer); };
}
