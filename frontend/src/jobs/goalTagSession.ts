import type { HostClient } from '../bridge/client';

const maxHolds = 1024;
const maxIdentityLength = 512;
const maxMessageLength = 2048;
export type GoalTagHold = { readonly principal: string; readonly host: string; readonly jobId: string; readonly goalId: string; readonly token: symbol; readonly status: 'pending' | 'unconfirmed'; readonly message: string };
type Snapshot = { readonly holds: ReadonlyMap<string, GoalTagHold> };
type Store = { snapshot: Snapshot; listeners: Set<() => void> };
const stores = new WeakMap<HostClient, Store>();
const empty: Snapshot = { holds: new Map() };
const keyOf = (principal: string, host: string, jobId: string) => JSON.stringify([principal, host, jobId]);
function storeFor(client: HostClient): Store {
  let store = stores.get(client);
  if (!store) { store = { snapshot: empty, listeners: new Set() }; stores.set(client, store); }
  return store;
}
function publish(store: Store, holds: Map<string, GoalTagHold>) {
  store.snapshot = { holds };
  store.listeners.forEach((notify) => notify());
}
export function readGoalTagHolds(client: HostClient | undefined): Snapshot { return client ? storeFor(client).snapshot : empty; }
export function subscribeGoalTagHolds(client: HostClient | undefined, notify: () => void): () => void {
  if (!client) return () => {};
  const store = storeFor(client); store.listeners.add(notify); return () => { store.listeners.delete(notify); };
}
export function findGoalTagHold(snapshot: Snapshot, principal: string, host: string, jobId: string): GoalTagHold | undefined { return snapshot.holds.get(keyOf(principal, host, jobId)); }
export function reserveGoalTag(client: HostClient, principal: string, host: string, jobId: string, goalId: string): GoalTagHold | null {
  if (!principal || !host || !jobId || !goalId || [principal, host, jobId, goalId].some((value) => value.length > maxIdentityLength)) return null;
  const store = storeFor(client); const key = keyOf(principal, host, jobId);
  if (store.snapshot.holds.has(key) || store.snapshot.holds.size >= maxHolds) return null;
  const hold: GoalTagHold = { principal, host, jobId, goalId, token: Symbol(), status: 'pending', message: `The goal tag for job ${jobId} and goal ${goalId} is pending.` };
  const next = new Map(store.snapshot.holds); next.set(key, hold); publish(store, next); return hold;
}
export function finishGoalTag(client: HostClient, hold: GoalTagHold, message?: string): void {
  const store = storeFor(client); const key = keyOf(hold.principal, hold.host, hold.jobId);
  if (store.snapshot.holds.get(key)?.token !== hold.token) return;
  const next = new Map(store.snapshot.holds);
  if (message === undefined) next.delete(key); else next.set(key, { ...hold, status: 'unconfirmed', message: message.length > maxMessageLength ? `${message.slice(0, maxMessageLength)}…` : message });
  publish(store, next);
}
const definiteCodes = new Set(['ERR-JOB-INVALID', 'ERR-JOB-CONFLICT', 'ERR-JOB-MISSING', 'ERR-JOB-DENIED', 'ERR-GOAL-INVALID', 'ERR-GOAL-CONFLICT', 'ERR-GOAL-MISSING', 'ERR-ADMISSION-QUEUE-FULL', 'ERR-GENERATION-STALE', 'ERR-CONFIG-STALE']);
export function goalTagDefinitelyRefused(error: unknown): boolean {
  const code = typeof error === 'object' && error !== null && !Array.isArray(error) ? (error as Record<string, unknown>).code : undefined;
  return typeof code === 'string' && definiteCodes.has(code);
}
export const goalTagCapacity = maxHolds;
