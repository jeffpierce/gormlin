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
