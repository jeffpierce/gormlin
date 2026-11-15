import type { HostReady } from './clientTypes';

export type HostReadyIdentity = Pick<HostReady, 'endpoint'> & { readonly host_ready_overflow?: true };

function copyEndpoint(ready: HostReady): HostReadyIdentity['endpoint'] {
  const endpoint = ready.endpoint;
  return endpoint && typeof endpoint === 'object' && !Array.isArray(endpoint)
    ? Object.freeze({ principal_id: endpoint.principal_id, endpoint_id: endpoint.endpoint_id, host_id: endpoint.host_id }) : undefined;
}

// Protect the stored identity as well as subscription snapshots from mutation.
export function freezeReadyIdentity(ready: HostReady): HostReady {
  return Object.freeze({ ...ready, endpoint: copyEndpoint(ready) });
}

// Nested identity notifications retain arrival order. A bounded overflow
// explicitly invalidates identity evidence before delivering the latest value.
export function createReadySubscriptions() {
  const listeners = new Set<{ fn: (ready: HostReadyIdentity) => void }>();
  const queue: Array<{ ready: HostReadyIdentity; overflow: boolean }> = [];
  const capacity = 64;
  let dispatching = false;
  let continuation: ReturnType<typeof setTimeout> | undefined;

  function subscribe(fn: (ready: HostReadyIdentity) => void): () => void {
    const entry = { fn };
    listeners.add(entry);
    return () => { listeners.delete(entry); };
  }

  function sameIdentity(left: HostReadyIdentity, right: HostReadyIdentity): boolean {
    const a = left.endpoint, b = right.endpoint;
    return !!a && !!b && [a.principal_id, a.endpoint_id, a.host_id].every(
      value => typeof value === 'string' && value.length > 0 && value.trim() === value,
    ) && a.principal_id === b.principal_id && a.endpoint_id === b.endpoint_id && a.host_id === b.host_id;
  }

  function deliver(ready: HostReadyIdentity): void {
    for (const entry of [...listeners]) {
      if (!listeners.has(entry)) continue;
      try { entry.fn(ready); }
      catch { try { console.warn('bridge.client.ready_listener_failed'); } catch { /* optional diagnostics */ } }
    }
  }

  function overflowNotice(ready: HostReadyIdentity): void {
    try { console.warn('bridge.client.ready_subscription_overflow'); } catch { /* optional diagnostics */ }
    deliver(Object.freeze({ ...ready, endpoint: undefined, host_ready_overflow: true }));
  }

  function drain(): void {
    if (dispatching || !queue.length) return;
    if (continuation !== undefined) { clearTimeout(continuation); continuation = undefined; }
    dispatching = true;
    try {
      let delivered = 0;
      let last: HostReadyIdentity | undefined;
      while (queue.length && delivered < capacity) {
        const next = queue.shift()!;
        if (next.overflow) overflowNotice(next.ready);
        deliver(next.ready);
        last = next.ready;
        delivered++;
      }
      if (queue.length) {
        // A listener can synchronously create work forever. Invalidate now,
        // keep the newest observation, and continue in one owned timer.
        const latest = queue[queue.length - 1].ready;
        const duplicatesOnly = last !== undefined && queue.every(item => !item.overflow && sameIdentity(item.ready, last));
        queue.length = 0;
        queue.push({ ready: latest, overflow: false });
        if (!duplicatesOnly) overflowNotice(latest);
        continuation = setTimeout(() => { continuation = undefined; drain(); }, 0);
      }
    } finally { dispatching = false; }
  }

  function publish(ready: HostReady): void {
    const snapshot = Object.freeze({ endpoint: copyEndpoint(ready) });
    if (queue.length < capacity) queue.push({ ready: snapshot, overflow: false });
    else {
      const tail = queue[queue.length - 1];
      // At capacity, adjacent equal identities can share one notification.
      // Other transitions require an explicit loss-of-history notification.
      const overflow = tail.overflow || !sameIdentity(tail.ready, snapshot);
      queue[queue.length - 1] = { ready: snapshot, overflow };
    }
    drain();
  }
  return { subscribe, publish };
}
