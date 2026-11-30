import { createHostClient, type HostClient, type HostReady } from './client';
import { readReady } from './clientReady';
import { HostChannelPostError } from './hostChannel';
import { createReconnectController, ReconnectFailure, type ReconnectConnection, type ReconnectController,
  type ReconnectStatus, type RecoveryContext } from './reconnectController';
import { createSocketChannel, type ChannelStatus, type SocketHostChannel } from './socketChannel';
import { closeFailureKind, socketDropFields, type SocketDrop } from './socketClose';
import { createTransport, type Transport } from './transport';
import { markConnecting, markHostReady, markSocketOpen } from './connectTiming';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { reportTransportOutage } from './transportOutage';

type RecoveryCallback = (epoch: number, context: RecoveryContext) => Promise<void>;
type CapturedReady = Readonly<{ epoch: number; hostIncarnation: string; ready: HostReady }>;
export interface BrowserBootstrap {
  readonly client: HostClient;
  readonly transport: Transport;
  readonly controller: ReconnectController;
  readyForEpoch(epoch: number, context: RecoveryContext): Promise<CapturedReady>;
}

// A closed epoch-zero placeholder lets the client subscribe before any socket exists.
function emptyChannel(): SocketHostChannel {
  const status: ChannelStatus = { epoch: 0, phase: 'closed', cause: 'Connection has not started.' };
  return {
    postMessage() { throw new HostChannelPostError('unsent', 'Connection has not started.'); },
    addEventListener() {}, status: () => status,
    subscribeStatus(fn) { fn(status); return () => undefined; }, close() {},
  };
}

/**
 * One record per transport drop, taken when the socket died. The diagnostic
 * outbox holds it while the transport is down, so the host learns the drop on
 * the next connection instead of dating it by the flush.
 */
function reportSocketDrop(drop: SocketDrop): void {
  reportActiveUIEvent({ level: 'info', event: 'bridge.socket.drop', surface: 'shell', cause: drop.cause,
    fields: socketDropFields(drop) });
}

/** Construct once before rendering; install page client/transport before any component reads them. */
export function createBrowserBootstrap(options: {
  refreshViews: RecoveryCallback;
}): BrowserBootstrap {
  const url = new URL('/lan/ws', window.location.href);
  if (url.protocol !== 'http:' && url.protocol !== 'https:') throw new Error('Browser view requires HTTP or HTTPS.');
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  const transport = createTransport({ mode: 'browser', channel: emptyChannel() });
  const client = createHostClient({ transport });
  let captured: CapturedReady | undefined;

  const controller = createReconnectController({ client, refreshViews: options.refreshViews,
    // The one record of a dropped socket. Every read it rejected says 'disconnected' itself
    // and repeats on the new connection, so none of those restate it (bridge/transportDropCause.ts).
    // One record per outage: only the first close of a failing run reports (transportOutage.ts),
    // keyed on its cause, so the epoch does not defeat the outbox's repeat window.
    onTransportClosed: (_epoch, failure, firstOfOutage) =>
      reportTransportOutage(failure.message, firstOfOutage, reportActiveUIEvent),
    async connect(attempt): Promise<ReconnectConnection> {
      markConnecting(attempt.epoch);
      const channel = createSocketChannel(url, { maxMessageBytes: 64 * 1024 * 1024,
        maxBufferedBytes: 64 * 1024 * 1024 }, attempt.epoch, { onDrop: reportSocketDrop });
      // The channel drops its listeners when it closes, so this needs no unsubscribe.
      channel.subscribeStatus((state) => { if (state.phase === 'open') markSocketOpen(attempt.epoch); });
      let installed = false;
      let stopReady = () => {};
      let readyValue: CapturedReady | undefined;
      let resolveReady: ((value: CapturedReady) => void) | undefined;
      let rejectReady: ((error: ReconnectFailure) => void) | undefined;
      const cleanup = () => { stopReady(); stopReady = () => {}; };
      const failed = (message: string) => {
        cleanup(); rejectReady?.(new ReconnectFailure('unknown', message));
        resolveReady = undefined; rejectReady = undefined;
      };
      const close = () => { failed('Connection closed before HostReady.'); channel.close(); };
      const abort = () => close();
      attempt.signal.addEventListener('abort', abort, { once: true });
      const status = (): ReconnectStatus => {
        const state = channel.status();
        return { epoch: state.epoch, phase: state.phase,
          ...(state.phase === 'closed' ? { failure: new ReconnectFailure(closeFailureKind(state.close), state.cause ?? 'Connection closed.') } : {}) };
      };
      return {
        epoch: attempt.epoch,
        install(owner) {
          if (owner !== client || !attempt.isCurrent()) return;
          captured = undefined;
          // Subscribe before installing: no cached ready from a previous channel is accepted.
          stopReady = transport.subscribe(env => {
            if (!installed || !attempt.isCurrent() || transport.connection?.().epoch !== attempt.epoch
              || env.kind !== 'event' || env.schema_version !== 'gormlin.host.ready.v1') return;
            const ready = readReady(env.payload);
            const payload = env.payload as { host_incarnation?: unknown } | null;
            const incarnation = payload?.host_incarnation;
            if (!ready || typeof incarnation !== 'string' || !incarnation) return;
            readyValue = { epoch: attempt.epoch, hostIncarnation: incarnation, ready };
            markHostReady(attempt.epoch);
            captured = readyValue;
            cleanup(); resolveReady?.(readyValue); resolveReady = undefined; rejectReady = undefined;
          });
          installed = true;
          transport.replaceChannel!(channel);
        },
        status,
        subscribeStatus(fn) { return channel.subscribeStatus(() => fn(status())); },
        ready(owner) {
          if (owner !== client || !installed || !attempt.isCurrent())
            return Promise.reject(new ReconnectFailure('unknown', 'Connection attempt is no longer current.'));
          if (readyValue) return Promise.resolve(readyValue);
          return new Promise((resolve, reject) => {
            resolveReady = resolve; rejectReady = reject;
          });
        },
        close() { attempt.signal.removeEventListener('abort', abort); close(); },
      };
    },
  });
  return { client, transport, controller,
    async readyForEpoch(epoch, context) {
      if (context.signal.aborted || !context.isCurrent() || captured?.epoch !== epoch
        || captured.hostIncarnation !== context.hostIncarnation)
        throw new ReconnectFailure('unknown', 'HostReady belongs to another connection.');
      return captured;
    },
  };
}
