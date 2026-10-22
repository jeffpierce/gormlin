import type { HostClient, HostReady } from '../bridge/client';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

// Startup owns its lifetime; expiry of one transport observation does not
// require a reload or a manual repair before a later ready event can arrive.
export async function waitForHostReady(client: Pick<HostClient, 'ready'>, signal: AbortSignal): Promise<HostReady> {
  let delay = 250;
  while (!signal.aborted) {
    try {
      const ready = await client.ready();
      if (signal.aborted) throw new DOMException('Startup observer closed.', 'AbortError');
      return ready;
    } catch (error) {
      if (signal.aborted) throw new DOMException('Startup observer closed.', 'AbortError');
      const cause = typeof error === 'object' && error !== null && 'code' in error
        ? String(error.code) : 'host_ready_unavailable';
      recordDiagnosticMetadata('host.ready.waiting', { cause });
      await wait(delay, signal);
      delay = Math.min(delay * 2, 5_000);
    }
  }
  throw new DOMException('Startup observer closed.', 'AbortError');
}

function wait(delay: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const finish = () => {
      clearTimeout(timer);
      signal.removeEventListener('abort', finish);
      resolve();
    };
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
    if (signal.aborted) finish();
  });
}
