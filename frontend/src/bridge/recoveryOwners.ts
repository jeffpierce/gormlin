import type { RecoveryContext } from './reconnectController';

export type Recovery = (epoch: number, context: RecoveryContext) => Promise<void>;
type Fields = Readonly<Record<string, string | number | boolean | null>>;

/**
 * Who runs the page's view recovery, and who may stop the socket. The socket opens before any component
 * exists (main.tsx), so it belongs to the page, not to the component that registers a recovery callback. A
 * component that unmounts (the first-run page handing over to the shell, a remount, React's dev double-run)
 * only gives up its callback: the connection is stopped when nobody has taken the callback over within
 * graceMs, and a newer owner always keeps the live socket. Every register, hand-off and stop is logged with
 * who did it and why.
 */
export function createRecoveryOwners(controls: { start(): void; stop(): void },
  log: (event: string, fields: Fields) => void,
  after: (run: () => void, ms: number) => () => void, graceMs = 500) {
  let seq = 0;
  let owner: { id: number; who: string; run: Recovery } | undefined;
  let cancelStop: (() => void) | undefined;
  return {
    current: (): Recovery | undefined => owner?.run,
    /** A reconnect someone asked for (the Retry button, the page coming back online): who and why are logged, then the
     * connection is closed and opened again. The owner keeps its recovery callback, which runs on the new HostReady. */
    restart(who: string, cause: string): void {
      log('bridge.runtime.restart', { who, cause, owner_id: owner?.id ?? null });
      controls.stop(); controls.start();
    },
    register(who: string, run: Recovery): () => void {
      const id = ++seq;
      const replaced = owner;
      owner = { id, who, run };
      if (cancelStop) {
        cancelStop(); cancelStop = undefined;
        log('bridge.runtime.stop_cancelled', { who, owner_id: id, cause: 'a new owner took over before the grace period ended' });
      }
      controls.start(); // a no-op while the socket runs; restarts one that a real stop closed
      log('bridge.runtime.owner', { who, owner_id: id, action: 'registered', replaced_owner_id: replaced?.id ?? null });
      return () => {
        if (owner?.id !== id) {
          log('bridge.runtime.owner', { who, owner_id: id, action: 'released', stop: 'skipped', cause: 'a newer owner holds the connection' });
          return;
        }
        owner = undefined;
        log('bridge.runtime.owner', { who, owner_id: id, action: 'released', stop: 'pending', grace_ms: graceMs });
        cancelStop = after(() => {
          cancelStop = undefined;
          if (owner) return;
          log('bridge.runtime.stop', { who, owner_id: id, cause: 'last owner unmounted and no new owner registered', grace_ms: graceMs });
          controls.stop();
        }, graceMs);
      };
    },
  };
}
