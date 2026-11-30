import { HostChannelPostError, type HostChannel } from './hostChannel';
import { classifySocketClose, classifySocketError, type SocketClose, type SocketDrop } from './socketClose';

export type ChannelStatus = Readonly<{
  epoch: number;
  phase: 'connecting' | 'open' | 'closed';
  cause?: string;
  retryable?: boolean;
  /** The typed close evidence, when the socket closed on the peer's word. */
  close?: SocketClose;
}>;

/** How a channel reports the transport drop it just saw. */
export type SocketChannelOptions = Readonly<{
  /** Called once per transport drop, at the moment it happens. */
  onDrop?: (drop: SocketDrop) => void;
}>;

export interface SocketHostChannel extends HostChannel {
  status(): ChannelStatus;
  subscribeStatus(fn: (status: ChannelStatus) => void): () => void;
  close(): void;
}

export type SocketLimits = Readonly<{
  maxMessageBytes: number;
  maxBufferedBytes: number;
}>;

const MAX_SOCKET_BYTES = 64 * 1024 * 1024;

function validBound(value: number): boolean {
  return Number.isSafeInteger(value) && value > 0 && value <= MAX_SOCKET_BYTES;
}

function messageBytes(message: string): number {
  return new TextEncoder().encode(message).byteLength;
}

/** Creates a single-use browser WebSocket channel. It never reconnects or queues. */
export function createSocketChannel(
  url: URL,
  limits: SocketLimits,
  epoch: number,
  options: SocketChannelOptions = {},
): SocketHostChannel {
  if (!(url instanceof URL) || (url.protocol !== 'ws:' && url.protocol !== 'wss:')) {
    throw new TypeError('socket URL must use ws or wss');
  }
  if (!validBound(limits.maxMessageBytes) || !validBound(limits.maxBufferedBytes)) {
    throw new RangeError('socket byte limits must be positive integers up to 64 MiB');
  }
  if (!Number.isSafeInteger(epoch) || epoch < 0) {
    throw new RangeError('socket epoch must be a non-negative safe integer');
  }

  const socket = new WebSocket(url);
  const messageListeners = new Set<(event: { data: unknown }) => void>();
  const statusListeners = new Set<(status: ChannelStatus) => void>();
  let current: ChannelStatus = Object.freeze({ epoch, phase: 'connecting' });
  let disposed = false;
  const createdAt = performance.now();
  let openedAt: number | undefined;
  let lastInboundAt: number | undefined;

  // One record per drop, taken now: the channel finishes on the first close or
  // error, so the later events of the same socket are ignored.
  const reportDrop = (close: SocketClose, cause: string): void => {
    const onDrop = options.onDrop;
    if (onDrop === undefined) return;
    const at = performance.now();
    onDrop({
      epoch, code: close.code, kind: close.kind, cause,
      socket_age_ms: Math.round(at - (openedAt ?? createdAt)),
      ms_since_last_inbound: lastInboundAt === undefined ? null : Math.round(at - lastInboundAt),
      dropped_at: new Date().toISOString(),
    });
  };

  const publish = (next: ChannelStatus): void => {
    current = Object.freeze(next);
    statusListeners.forEach((listener) => listener(current));
  };
  const finish = (next: ChannelStatus): void => {
    if (disposed) return;
    disposed = true;
    socket.removeEventListener('open', onOpen);
    socket.removeEventListener('message', onMessage);
    socket.removeEventListener('error', onError);
    socket.removeEventListener('close', onClose);
    current = Object.freeze(next);
    messageListeners.clear();
    const listeners = [...statusListeners];
    statusListeners.clear();
    listeners.forEach((listener) => listener(current));
  };
  const onOpen = (): void => {
    if (disposed) return;
    openedAt = performance.now();
    publish({ epoch, phase: 'open' });
  };
  const onMessage = (event: MessageEvent): void => {
    if (disposed) return;
    lastInboundAt = performance.now();
    const delivered = { data: event.data };
    messageListeners.forEach((listener) => listener(delivered));
  };
  const onError = (): void => {
    if (!disposed && current.phase !== 'closed') {
      const close = classifySocketError();
      reportDrop(close, 'socket transport error');
      finish({ epoch, phase: 'closed', cause: 'socket transport error', retryable: close.retryable, close });
      try { socket.close(); } catch { /* already unusable */ }
    }
  };
  const onClose = (event: CloseEvent): void => {
    if (disposed) return;
    const close = classifySocketClose(event.code);
    const cause = event.code === 1000
      ? 'socket closed by peer'
      : `socket closed by peer (code ${event.code})`;
    reportDrop(close, cause);
    finish({ epoch, phase: 'closed', cause, retryable: close.retryable, close });
  };

  socket.addEventListener('open', onOpen);
  socket.addEventListener('message', onMessage);
  socket.addEventListener('error', onError);
  socket.addEventListener('close', onClose);

  return {
    postMessage(message: string): void {
      if (current.phase !== 'open' || disposed || socket.readyState !== WebSocket.OPEN) {
        throw new HostChannelPostError('unsent', 'socket is not open');
      }
      const bytes = messageBytes(message);
      if (bytes > limits.maxMessageBytes) {
        throw new HostChannelPostError('unsent', 'message exceeds the configured byte limit');
      }
      if (socket.bufferedAmount + bytes > limits.maxBufferedBytes) {
        throw new HostChannelPostError('unsent', 'socket buffered byte limit would be exceeded');
      }
      try {
        socket.send(message);
      } catch {
        const close = classifySocketError();
        reportDrop(close, 'socket send failed; delivery is uncertain');
        finish({ epoch, phase: 'closed', cause: 'socket send failed; delivery is uncertain', retryable: close.retryable, close });
        try { socket.close(); } catch { /* preserve the send failure */ }
        throw new HostChannelPostError('uncertain', 'socket send failed; delivery is uncertain');
      }
    },
    addEventListener(type: 'message', listener: (event: { data: unknown }) => void): void {
      if (type !== 'message' || disposed) return;
      messageListeners.add(listener);
    },
    status(): ChannelStatus {
      return current;
    },
    subscribeStatus(listener: (status: ChannelStatus) => void): () => void {
      if (disposed) {
        listener(current);
        return () => undefined;
      }
      statusListeners.add(listener);
      listener(current);
      return (): void => { statusListeners.delete(listener); };
    },
    close(): void {
      if (disposed) return;
      finish({ epoch, phase: 'closed', cause: 'socket closed locally' });
      try { socket.close(); } catch { /* close is idempotent */ }
    },
  };
}
