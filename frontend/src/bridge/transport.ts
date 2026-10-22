interface HostMessageEvent {
  readonly data: unknown;
}

interface NativeHostChannel {
  postMessage(message: string): void;
  addEventListener(
    type: 'message',
    listener: (event: HostMessageEvent) => void,
  ): void;
}

interface WindowWithHost extends Window {
  readonly gormlinHost?: NativeHostChannel | null;
  readonly chrome?: {
    readonly webview?: NativeHostChannel | null;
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
  | { ok: false; code: 'no-host' };

export interface Transport {
  send(env: FlatEnvelope): SendResult;
  subscribe(fn: (env: FlatEnvelope) => void): () => void;
  state(): HostState;
}

// One listener and decoder serve every page client that uses the same native
// channel. Each client still owns its own correlated requests and subscribers.
const transports = new WeakMap<NativeHostChannel, Transport>();

type HostProbe =
  | { state: 'host'; channel: NativeHostChannel }
  | { state: 'no-host'; reason: string };

type MessageDirection = 'in' | 'out';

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

function debugMessage(
  direction: MessageDirection,
  env: Pick<FlatEnvelope, 'kind' | 'schema_version' | 'correlation_id'>,
  bytes: number,
): void {
  console.debug('bridge.transport.message', {
    direction,
    kind: env.kind,
    schema_version: env.schema_version,
    correlation_id: env.correlation_id,
    byte_length: bytes,
  });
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

export function createTransport(): Transport {
  const probe = probeHost();
  if (probe.state === 'host') {
    const existing = transports.get(probe.channel);
    if (existing !== undefined) return existing;
  }
  const hostState = stateFromProbe(probe);
  const subscribers = new Set<(env: FlatEnvelope) => void>();
  let lastHostReady: FlatEnvelope | null = null;

  if (probe.state === 'host') {
    probe.channel.addEventListener('message', (event: HostMessageEvent): void => {
      let data: unknown;
      try {
        data = event.data;
      } catch {
        warnMalformed(0, 'unreadable message');
        return;
      }

      const bytes = inboundByteLength(data);
      let env: FlatEnvelope | undefined;
      try {
        env = decodeInbound(data);
      } catch {
        warnMalformed(bytes, 'unreadable envelope');
        return;
      }
      if (env === undefined) {
        warnMalformed(bytes, 'invalid envelope');
        return;
      }
      debugMessage('in', env, bytes);
      if (env.kind === 'event' && env.schema_version === 'gormlin.host.ready.v1') {
        lastHostReady = env;
      }
      subscribers.forEach((subscriber) => subscriber(env));
    });
  }

  const transport: Transport = {
    send(env: FlatEnvelope): SendResult {
      if (hostState.state === 'no-host') {
        debugMessage('out', env, 0);
        return { ok: false, code: 'no-host' };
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
      debugMessage('out', env, byteLength(message));
      hostState.post(message);
      return { ok: true };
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
      return hostState;
    },
  };
  if (probe.state === 'host') transports.set(probe.channel, transport);
  return transport;
}
