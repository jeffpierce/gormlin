import type { OllamaSetupConsent } from '../bridge/onboardingLocalClient';

// This bounds unresolved frontend owners, not the durable Jobs history. A
// full table refuses the next mutation before the request is entered.
export const SETUP_PENDING_SCOPE_LIMIT = 8;
export type SetupPendingKind = 'start' | 'cancel';

export class SetupPendingScope {
  operationID?: string;
  startID?: string;
  cancelID?: string;
  cancelCommandID?: string;
  private consent?: OllamaSetupConsent;
  /** Exact host tuple for qualified records; unqualified records are local incarnations only. */
  constructor(readonly key: string, readonly scope: string | undefined) {}
  get startConsent(): OllamaSetupConsent | undefined { return this.consent; }
  set startConsent(value: OllamaSetupConsent | undefined) { this.consent = value ? Object.freeze({ ...value }) : undefined; }
}

export interface SetupPendingReservation {
  readonly record: SetupPendingScope;
  readonly token: number;
}
export interface SetupPendingRecovery { readonly kind: SetupPendingKind; readonly token: number }

type Entry = { readonly record: SetupPendingScope; start?: number; cancel?: number; parked?: boolean };

/** Page-lifetime ownership; a missing saved job is never a release signal. */
export class SetupPendingScopes {
  private readonly held = new Map<string, Entry>();
  private active: SetupPendingScope;
  private incarnation = 0;
  private serial = 0;

  constructor(initialScope?: string) { this.active = this.create(initialScope); }
  get current(): SetupPendingScope { return this.active; }
  hasPending(): boolean { return this.held.size !== 0; }
  get pendingCount(): number { return this.held.size; }
  get otherPendingCount(): number { return this.held.size - (this.held.has(this.active.key) ? 1 : 0); }
  get unqualifiedElsewhere(): boolean { return [...this.held.values()].some((entry) => entry.record !== this.active && entry.record.scope === undefined); }

  /** Expose only anonymous actions for this principal; do not transfer a record. */
  recoveries(scope: string | undefined): SetupPendingRecovery[] {
    const principal = scopePrincipal(scope); if (!principal) return [];
    const result: SetupPendingRecovery[] = [];
    for (const entry of this.held.values()) {
      if (entry.record === this.active || scopePrincipal(entry.record.scope) !== principal) continue;
      if (entry.start !== undefined) result.push({ kind: 'start', token: entry.start });
      if (entry.cancel !== undefined) result.push({ kind: 'cancel', token: entry.cancel });
    }
    return result;
  }
  recovery(scope: string | undefined, kind: SetupPendingKind, token: number): SetupPendingScope | undefined {
    const principal = scopePrincipal(scope); if (!principal) return undefined;
    for (const entry of this.held.values()) if (entry.record !== this.active && entry[kind] === token && scopePrincipal(entry.record.scope) === principal) return entry.record;
    return undefined;
  }

  /** A repeated unqualified ready must pass rotateUnqualified=true. */
  select(scope: string | undefined, rotateUnqualified = false): SetupPendingScope {
    if (scope === undefined && !rotateUnqualified && this.active.scope === undefined) return this.active;
    if (scope !== undefined && this.active.scope === scope) return this.active;
    const existing = scope === undefined ? undefined : [...this.held.values()].find((entry) => !entry.parked && entry.record.scope === scope);
    this.active = existing?.record ?? this.create(scope);
    return this.active;
  }

  /** Holds the record before publishing or invoking any external effect. */
  reserve(kind: SetupPendingKind): SetupPendingReservation | undefined {
    const record = this.active;
    let entry = this.held.get(record.key);
    if (entry && (entry.record !== record || entry[kind] !== undefined)) return undefined;
    if ((!entry && this.held.size >= SETUP_PENDING_SCOPE_LIMIT) || this.serial >= Number.MAX_SAFE_INTEGER) return undefined;
    if (!entry) { entry = { record }; this.held.set(record.key, entry); }
    const token = ++this.serial;
    entry[kind] = token;
    return { record, token };
  }

  isCurrent(record: SetupPendingScope, kind: SetupPendingKind, token: number): boolean {
    const entry = this.held.get(record.key);
    return entry?.record === record && entry[kind] === token;
  }

  token(record: SetupPendingScope, kind: SetupPendingKind): number | undefined {
    const entry = this.held.get(record.key);
    return entry?.record === record ? entry[kind] : undefined;
  }

  /** Keep an explicitly reviewed unknown start while allowing a new admission. */
  parkStart(record: SetupPendingScope, token: number): boolean {
    const entry = this.held.get(record.key);
    if (!entry || entry.record !== record || record !== this.active || entry.start !== token || entry.cancel !== undefined || !record.startID || !record.startConsent) return false;
    const next = this.create(record.scope); entry.parked = true; this.active = next; return true;
  }

  /** Clear the exact kind's fields first; other held kinds are never removed. */
  settle(record: SetupPendingScope, kind: SetupPendingKind, token: number): boolean {
    const entry = this.held.get(record.key);
    if (!entry || entry.record !== record || entry[kind] !== token) return false;
    if (kind === 'start' ? Boolean(record.startID || record.startConsent) : Boolean(record.cancelID || record.cancelCommandID)) return false;
    const other = kind === 'start' ? 'cancel' : 'start';
    if (entry[other] === undefined && (record.startID || record.startConsent || record.cancelID || record.cancelCommandID)) return false;
    delete entry[kind];
    if (entry.start === undefined && entry.cancel === undefined) {
      this.held.delete(record.key);
      if (this.active === record) { this.active = new SetupPendingScope(record.key, record.scope); this.active.operationID = record.operationID; }
    }
    return true;
  }

  private create(scope: string | undefined): SetupPendingScope {
    if (this.incarnation >= Number.MAX_SAFE_INTEGER) throw new Error('Setup identity incarnation capacity exhausted.');
    return new SetupPendingScope(`${scope === undefined ? 'u' : 'q'}:${++this.incarnation}`, scope);
  }
}

function scopePrincipal(scope: string | undefined): string | undefined {
  if (!scope) return undefined;
  try { const parsed: unknown = JSON.parse(scope); return Array.isArray(parsed) && parsed.length === 3 && parsed.every((value) => typeof value === 'string' && value.trim()) ? parsed[0] : undefined; }
  catch { return undefined; }
}
