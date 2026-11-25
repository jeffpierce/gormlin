import { installBrowserCrypto } from './browserCrypto';
import { createBrowserBootstrap, type BrowserBootstrap } from './browserBootstrap';
import { installPageHostClient } from './client';
import { installPageTransport } from './transport';
import type { RecoveryContext } from './reconnectController';

type Recovery = (epoch: number, context: RecoveryContext) => Promise<void>;
let runtime: BrowserBootstrap | undefined;
let refreshViews: Recovery | undefined;
export function browserRuntime(): BrowserBootstrap | undefined { return runtime; }
export function isBrowserView(): boolean { return runtime !== undefined; }
export function initializeBrowserRuntime(): BrowserBootstrap | undefined {
  if (runtime || (location.protocol !== 'http:' && location.protocol !== 'https:')) return runtime;
  installBrowserCrypto();
  runtime = createBrowserBootstrap({ refreshViews: (epoch, context) => {
    if (!refreshViews) return Promise.reject(new Error('Browser view refresh is not installed.'));
    return refreshViews(epoch, context);
  } });
  installPageTransport(runtime.transport);
  installPageHostClient(runtime.client);
  return runtime;
}
export function registerBrowserRecovery(next: Recovery): () => void {
  refreshViews = next;
  runtime?.controller.start();
  return () => { if (refreshViews === next) { runtime?.controller.stop(); refreshViews = undefined; } };
}
