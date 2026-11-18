import { HostChannelPostError, type HostChannel } from './hostChannel';
import type { ChannelStatus, SocketHostChannel } from './socketChannel';

interface WindowWithHost extends Window {
  readonly gormlinHost?: HostChannel | null;
  readonly chrome?: {
    readonly webview?: HostChannel | null;
  };
}

// TODO(join): replace with ./schemas when the sibling schema module lands.
export interface FlatEnvelope {
  kind: string;
  schema_version: string;
  correlation_id: string;
  payload: unknown;
}

export type HostState =
  | { state: 'host'; post: (message: string) => void }
  | { state: 'no-host'; reason: string };

export type SendResult =
  | { ok: true }
  | { ok: false; code: 'no-host' | 'channel-error'; delivery: 'unsent' | 'uncertain'; cause: string };

export type TransportOptions =
  | { mode: 'native' }
  | { mode: 'browser'; channel: SocketHostChannel };

export interface Transport {
  send(env: FlatEnvelope): SendResult;
  subscribe(fn: (env: FlatEnvelope) => void): () => void;
  state(): HostState;
  connection?(): ChannelStatus;
  subscribeConnection?(fn: (status: ChannelStatus) => void): () => void;
  replaceChannel?(channel: SocketHostChannel): void;
}

// One listener and decoder serve every page client that uses the same native
// channel. Each client still owns its own correlated requests and subscribers.
const transports = new WeakMap<HostChannel, Transport>();

type HostProbe =
  | { state: 'host'; channel: HostChannel }
  | { state: 'no-host'; reason: string };


const ownProperty = Object.prototype.hasOwnProperty;

function probeHost(): HostProbe {
  if (typeof window === 'undefined') {
    return { state: 'no-host', reason: 'window is unavailable' };
  }

  try {
    const page = window as WindowWithHost;
    const channel = page.gormlinHost ?? page.chrome?.webview;
    if (channel === undefined || channel === null) {
      return { state: 'no-host', reason: 'native host channel is unavailable' };
    }
    if (typeof channel.postMessage !== 'function') {
      return {
        state: 'no-host',
        reason: 'native host postMessage is unavailable',
      };
    }
    if (typeof channel.addEventListener !== 'function') {
      return {
        state: 'no-host',
        reason: 'native host message listener is unavailable',
      };
    }
    return { state: 'host', channel };
  } catch {
    return { state: 'no-host', reason: 'native host channel is unavailable' };
  }
}

function stateFromProbe(probe: HostProbe): HostState {
  if (probe.state === 'no-host') {
    return probe;
  }
  return {
    state: 'host',
    post: (message: string): void => {
      probe.channel.postMessage(message);
    },
  };
}

export function detectHost(): HostState {
  return stateFromProbe(probeHost());
}

function byteLength(value: string): number {
  return new TextEncoder().encode(value).byteLength;
}

function inboundByteLength(data: unknown): number {
  try {
    if (typeof data === 'string') {
      return byteLength(data);
    }
    const serialized = JSON.stringify(data);
    return typeof serialized === 'string' ? byteLength(serialized) : 0;
  } catch {
    return 0;
  }
}

// Per-message traffic is not written to the page console: the host's bridge debug module already records every
// receive and reply with its correlation id, and a console line per message turned an idle window into ~70 lines/s.
function noHostSend(env: Pick<FlatEnvelope, 'kind' | 'schema_version' | 'correlation_id'>): void {
  console.warn('bridge.transport.no_host', { kind: env.kind, schema_version: env.schema_version, correlation_id: env.correlation_id });
}

function warnMalformed(bytes: number, reason: string): void {
  console.warn('bridge.transport.malformed', {
    reason,
    byte_length: bytes,
  });
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function decodeInbound(data: unknown): FlatEnvelope | undefined {
  let outer: unknown = data;
  if (typeof data === 'string') {
    try {
      outer = JSON.parse(data) as unknown;
    } catch {
      return undefined;
    }
  }

  if (!isRecord(outer) || typeof outer.kind !== 'string' || !isRecord(outer.payload)) {
    return undefined;
  }

  const bridge = outer.payload;
  if (
    typeof bridge.schema_version !== 'string' ||
    typeof bridge.correlation_id !== 'string' ||
    !ownProperty.call(bridge, 'payload')
  ) {
    return undefined;
  }

  return {
    kind: outer.kind,
    schema_version: bridge.schema_version,
    correlation_id: bridge.correlation_id,
    payload: bridge.payload,
  };
}

let pageTransport: Transport | undefined;
export function installPageTransport(transport: Transport): void {
  if (pageTransport && pageTransport !== transport) throw new Error('Page transport already installed.');
  pageTransport = transport;
}
export function createTransport(options?: TransportOptions): Transport {
  if (options === undefined && pageTransport) return pageTransport;
  options ??= { mode: 'native' };
  const browserChannel = options.mode === 'browser' ? options.channel : null;
  const browser = browserChannel !== null;
  const probe: HostProbe = browserChannel !== null
    ? { state: 'host', channel: browserChannel }
    : probeHost();
  if (!browser && probe.state === 'host') {
    const existing = transports.get(probe.channel);
    if (existing !== undefined) return existing;
  }
  const subscribers = new Set<(env: FlatEnvelope) => void>();
  const connectionSubscribers = new Set<(status: ChannelStatus) => void>();
  let lastHostReady: FlatEnvelope | null = null;
  let channel = probe.state === 'host' ? probe.channel : null;
  let epoch = browserChannel?.status().epoch ?? 0;
  let connection = browserChannel?.status() ?? null;
  let stopStatus: (() => void) | null = null;

  const publishConnection = (status: ChannelStatus): void => {
    if (!browser || status.epoch !== epoch) return;
    connection = status;
    if (status.phase === 'closed') lastHostReady = null;
    connectionSubscribers.forEach((fn) => fn(status));
  };
  const attach = (next: HostChannel, nextEpoch: number): void => {
    channel = next;
    epoch = nextEpoch;
    next.addEventListener('message', (event): void => {
      if (channel !== next || epoch !== nextEpoch) return;
      let data: unknown;
      try { data = event.data; } catch { warnMalformed(0, 'unreadable message'); return; }
      const bytes = inboundByteLength(data);
      let env: FlatEnvelope | undefined;
      try { env = decodeInbound(data); } catch { warnMalformed(bytes, 'unreadable envelope'); return; }
      if (env === undefined) { warnMalformed(bytes, 'invalid envelope'); return; }
      if (env.kind === 'event' && env.schema_version === 'gormlin.host.ready.v1') lastHostReady = env;
      subscribers.forEach((subscriber) => subscriber(env));
    });
  };

  if (channel !== null) attach(channel, epoch);
  if (browserChannel !== null) {
    stopStatus = browserChannel.subscribeStatus(publishConnection);
  }

  const transport: Transport = {
    send(env: FlatEnvelope): SendResult {
      if (channel === null) {
        noHostSend(env);
        const cause = probe.state === 'no-host' ? probe.reason : 'native host channel is unavailable';
        return { ok: false, code: 'no-host', delivery: 'unsent', cause };
      }

      const message = JSON.stringify({
        kind: env.kind,
        payload: {
          schema_version: env.schema_version,
          correlation_id: env.correlation_id,
          payload: env.payload,
        },
      });
      if (typeof message !== 'string') {
        throw new Error('bridge transport could not serialize envelope');
      }
      try {
        channel.postMessage(message);
        return { ok: true };
      } catch (error) {
        const delivery = error instanceof HostChannelPostError ? error.delivery : 'uncertain';
        const cause = error instanceof Error ? error.message : 'host channel rejected the message';
        if (browserChannel !== null && channel === browserChannel) publishConnection(browserChannel.status());
        return { ok: false, code: 'channel-error', delivery, cause };
      }
    },

    subscribe(fn: (env: FlatEnvelope) => void): () => void {
      subscribers.add(fn);
      if (lastHostReady !== null) {
        fn(lastHostReady);
      }
      return (): void => {
        subscribers.delete(fn);
      };
    },

    state(): HostState {
      if (channel === null) return { state: 'no-host', reason: probe.state === 'no-host' ? probe.reason : 'native host channel is unavailable' };
      return { state: 'host', post: (message) => channel?.postMessage(message) };
    },
    ...(browserChannel !== null ? {
      connection: (): ChannelStatus => connection ?? browserChannel.status(),
      subscribeConnection(fn: (status: ChannelStatus) => void): () => void {
        connectionSubscribers.add(fn);
        if (connection !== null) fn(connection);
        return (): void => { connectionSubscribers.delete(fn); };
      },
      replaceChannel(next: SocketHostChannel): void {
        if (next.status().epoch <= epoch) throw new RangeError('replacement channel epoch must increase');
        const previous = channel;
        stopStatus?.();
        stopStatus = null;
        lastHostReady = null;
        connection = next.status();
        attach(next, connection.epoch);
        stopStatus = next.subscribeStatus(publishConnection);
        if (previous !== null && 'close' in previous && typeof previous.close === 'function') previous.close();
      },
    } : {}),
  };
  if (!browser && probe.state === 'host') transports.set(probe.channel, transport);
  return transport;
}
