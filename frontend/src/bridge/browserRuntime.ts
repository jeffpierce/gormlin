import { installBrowserCrypto } from './browserCrypto';
import { createBrowserBootstrap, type BrowserBootstrap } from './browserBootstrap';
import { installPageHostClient } from './client';
import { installPageTransport } from './transport';
import type { RecoveryContext } from './reconnectController';

type Recovery = (epoch: number, context: RecoveryContext) => Promise<void>;
type Handlers = { refreshViews: Recovery; reconcileRequests: Recovery };
let runtime: BrowserBootstrap | undefined;
let handlers: Handlers | undefined;
export function browserRuntime(): BrowserBootstrap | undefined { return runtime; }
export function isBrowserView(): boolean { return runtime !== undefined; }
export function initializeBrowserRuntime(): BrowserBootstrap | undefined {
  if (runtime || (location.protocol !== 'http:' && location.protocol !== 'https:')) return runtime;
  installBrowserCrypto();
  const invoke = (name: keyof Handlers): Recovery => (epoch, context) => {
    const handler = handlers?.[name];
    if (!handler) return Promise.reject(new Error(`Browser recovery ${name} is not installed.`));
    return handler(epoch, context);
  };
  runtime = createBrowserBootstrap({ refreshViews: invoke('refreshViews'), reconcileRequests: invoke('reconcileRequests') });
  installPageTransport(runtime.transport);
  installPageHostClient(runtime.client);
  return runtime;
}
export function registerBrowserRecovery(next: Handlers): () => void {
  handlers = next;
  runtime?.controller.start();
  return () => { if (handlers === next) { runtime?.controller.stop(); handlers = undefined; } };
}
