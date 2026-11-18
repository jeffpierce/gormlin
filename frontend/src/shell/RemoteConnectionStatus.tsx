import { useEffect, useSyncExternalStore } from 'react';
import { browserRuntime } from '../bridge/browserRuntime';

export function RemoteConnectionStatus() {
  const runtime = browserRuntime();
  if (!runtime) return null;
  return <ConnectionStatus controller={runtime.controller} />;
}

function ConnectionStatus({ controller }: { controller: NonNullable<ReturnType<typeof browserRuntime>>['controller'] }) {
  const state = useSyncExternalStore(controller.subscribe, controller.snapshot, controller.snapshot);
  useEffect(() => {
    const retryIfOffline = () => {
      if (controller.snapshot().phase === 'offline' && controller.snapshot().action !== 'sign-in' && document.visibilityState === 'visible') {
        controller.stop(); controller.start();
      }
    };
    window.addEventListener('online', retryIfOffline);
    document.addEventListener('visibilitychange', retryIfOffline);
    return () => { window.removeEventListener('online', retryIfOffline); document.removeEventListener('visibilitychange', retryIfOffline); };
  }, [controller]);
  if (state.phase === 'ready') return null;
  const message = state.phase === 'connecting' ? 'Connecting to Gormlin...'
    : state.phase === 'reconnecting' ? 'Reconnecting to Gormlin...'
      : state.phase === 'recovering' ? 'Refreshing your view...'
        : state.action === 'sign-in' ? 'Sign-in is required to reconnect.'
          : 'Connection unavailable.';
  return <div role={state.phase === 'offline' ? 'alert' : 'status'} className="remote-connection-status">
    <span>{message}</span>{state.cause && <span> {state.cause}</span>}
    {state.phase === 'offline' && <button type="button" onClick={() => { controller.stop(); controller.start(); }}>Retry</button>}
  </div>;
}
