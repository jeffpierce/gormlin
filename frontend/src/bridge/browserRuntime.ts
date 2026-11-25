import { installBrowserCrypto } from './browserCrypto';
import { createBrowserBootstrap, type BrowserBootstrap } from './browserBootstrap';
import { installPageHostClient } from './client';
import { markRecoveryStart } from './connectTiming';
import { installPageTransport } from './transport';
import { ReconnectFailure, type RecoveryContext } from './reconnectController';

type Recovery = (epoch: number, context: RecoveryContext) => Promise<void>;
let runtime: BrowserBootstrap | undefined;
let refreshViews: Recovery | undefined;
// Recoveries that started (HostReady arrived) before the app mounted and registered its recovery callback.
const waiting = new Set<() => void>();
export function browserRuntime(): BrowserBootstrap | undefined { return runtime; }
export function isBrowserView(): boolean { return runtime !== undefined; }

/** The socket opens before the app chunk loads, so a recovery can start before anyone can run it: it waits here. */
function recoveryCallback(epoch: number, context: RecoveryContext): Promise<Recovery> {
  if (refreshViews) return Promise.resolve(refreshViews);
  const began = performance.now();
  return new Promise<Recovery>((resolve, reject) => {
    const expired = () => context.signal.aborted || !context.isCurrent();
    const release = () => {
      waiting.delete(release); context.signal.removeEventListener('abort', give);
      if (expired() || !refreshViews) { give(); return; }
      console.info('bridge.recovery.app_ready', { epoch, waited_ms: Math.round(performance.now() - began) });
      resolve(refreshViews);
    };
    const give = () => {
      waiting.delete(release); context.signal.removeEventListener('abort', give);
      reject(new ReconnectFailure('transient', 'View recovery epoch expired.'));
    };
    waiting.add(release);
    context.signal.addEventListener('abort', give, { once: true });
  });
}

export function initializeBrowserRuntime(): BrowserBootstrap | undefined {
  if (runtime || (location.protocol !== 'http:' && location.protocol !== 'https:')) return runtime;
  installBrowserCrypto();
  runtime = createBrowserBootstrap({ refreshViews: async (epoch, context) => {
    const recover = await recoveryCallback(epoch, context);
    markRecoveryStart(epoch);
    return recover(epoch, context);
  } });
  installPageTransport(runtime.transport);
  installPageHostClient(runtime.client);
  return runtime;
}

/** Called from main.tsx before the app module graph loads: the socket and HostReady do not wait for the chunk. */
export function startBrowserRuntime(): BrowserBootstrap | undefined {
  const started = initializeBrowserRuntime();
  started?.controller.start();
  return started;
}

export function registerBrowserRecovery(next: Recovery): () => void {
  refreshViews = next;
  runtime?.controller.start(); // a no-op while running; restarts a connection the previous owner's cleanup stopped
  for (const release of [...waiting]) release();
  return () => { if (refreshViews === next) { runtime?.controller.stop(); refreshViews = undefined; } };
}
