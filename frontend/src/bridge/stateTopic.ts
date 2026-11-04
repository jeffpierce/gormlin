import { SchemaStateChanged, type StateTopic } from './generated/stateChanged.gen';
import type { HostClient } from './client';

export type StateTopicReason = 'push' | 'gap';
type TopicClient = Pick<HostClient, 'subscribeEvents' | 'uiEvent'>;

/**
 * Subscribes to one host-pushed state topic (gormlin.state.changed.v1). The host pushes only a revision
 * marker, never a delta, so any push that arrives means "read this scope once": onChange(scope, 'push').
 * Sequences are per (topic, scope) and advance by one per push. A sequence that is not exactly the
 * previous one plus one means a push was missed (or the host restarted the scope): it is logged as one
 * state.push.gap record (INFO, poll module) and onChange(scope, 'gap') runs the same single resync read.
 * There is no timer anywhere in this path.
 *
 * Residual: a push lost on a live page with no later push for that topic cannot be seen. The channel is
 * in-process CEF messaging, so a post fails only when the page is not live, and host.ready plus the
 * host's latest-state replay repair that case; there is deliberately no acknowledgement channel.
 */
export function subscribeStateTopic(client: TopicClient, topic: StateTopic,
  onChange: (scope: string, reason: StateTopicReason) => void): () => void {
  const last = new Map<string, number>();
  return client.subscribeEvents((event) => {
    if (event.schema_version !== SchemaStateChanged) return;
    const body = event.payload;
    if (body.topic !== topic || typeof body.scope !== 'string' || typeof body.sequence !== 'number'
      || !Number.isSafeInteger(body.sequence)) return;
    const scope = body.scope, got = body.sequence, previous = last.get(scope);
    last.set(scope, got);
    if (previous === undefined || got === previous + 1) { onChange(scope, 'push'); return; }
    void client.uiEvent({ level: 'info', event: 'state.push.gap', surface: 'shell',
      fields: { topic, scope, expected: previous + 1, got } }).catch(() => undefined);
    onChange(scope, 'gap');
  });
}

/**
 * Keeps a page view current from a pushed topic: one read when subscribed, then one read per push. A push that
 * lands while a read is in flight is not lost; exactly one more read runs after it settles. There is no timer.
 */
export function subscribePushedRead(client: TopicClient, topic: StateTopic, read: () => Promise<unknown>): () => void {
  let alive = true, running = false, again = false;
  const run = async (): Promise<void> => {
    if (running) { again = true; return; }
    running = true;
    try { await read(); } catch { /* the reader reports its own failure; the next push reads again */ }
    finally { running = false; if (again && alive) { again = false; void run(); } }
  };
  void run();
  const stop = subscribeStateTopic(client, topic, () => { void run(); });
  return () => { alive = false; stop(); };
}
