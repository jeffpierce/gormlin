/**
 * What a page socket's close code means, and whether the page may simply
 * reconnect.
 *
 * The LAN host closes a server-side page-channel teardown with 1001 "going
 * away" by default (closePump, internal/lanui/page_channel_pumps.go:62): the
 * viewer session ended, the host is restarting, or the listener is going down.
 * That is a normal transient end of one connection, so the page reconnects
 * with the usual backoff. closePump overrides the code for exactly three
 * causes (page_channel_pumps.go:64-69): 1009 for an oversized page message,
 * 1002 for an invalid page message (both final), and 1013 "try again later"
 * for a full output queue (retryable). closePump chooses no other code
 * (Gorilla's default handler may echo a peer's close code, e.g. 1000); the
 * rest of the table covers the browser's own and proxies' codes. See below.
 *
 * This module has no imports so Node's strip-only mode can load it directly.
 */

/** Why the socket closed, decided from the close code alone. */
export type SocketCloseKind = 'transient' | 'normal' | 'protocol' | 'oversize' | 'unknown';

/** The typed close evidence a channel publishes when it closes. */
export type SocketClose = Readonly<{
  /** The close code the peer sent, or null when the socket failed without one. */
  code: number | null;
  kind: SocketCloseKind;
  retryable: boolean;
}>;

/** The failure kind the reconnect controller acts on. */
export type SocketFailureKind = 'transient' | 'protocol' | 'oversize' | 'unknown';

type CloseRule = Readonly<{ kind: SocketCloseKind; retryable: boolean }>;

// Every close code the host sends, plus the browser's own transport codes. A
// code that is not listed ends the attempt: only a proven transient failure
// loops (frontend/src/bridge/reconnectController.ts).
const CLOSE_RULES: Readonly<Partial<Record<number, CloseRule>>> = {
  1000: { kind: 'normal', retryable: false },
  1001: { kind: 'transient', retryable: true },
  1002: { kind: 'protocol', retryable: false },
  1003: { kind: 'protocol', retryable: false },
  1006: { kind: 'transient', retryable: true },
  1007: { kind: 'protocol', retryable: false },
  1008: { kind: 'protocol', retryable: false },
  1009: { kind: 'oversize', retryable: false },
  1010: { kind: 'protocol', retryable: false },
  1011: { kind: 'transient', retryable: true },
  1012: { kind: 'transient', retryable: true },
  1013: { kind: 'transient', retryable: true },
  1014: { kind: 'transient', retryable: true },
  1015: { kind: 'transient', retryable: true },
};

/** Classifies the close code the peer sent. */
export function classifySocketClose(code: number): SocketClose {
  const rule = CLOSE_RULES[code];
  return rule === undefined
    ? { code, kind: 'unknown', retryable: false }
    : { code, kind: rule.kind, retryable: rule.retryable };
}

/** A transport error carries no close code: the socket failed under the page. */
export function classifySocketError(): SocketClose {
  return { code: null, kind: 'transient', retryable: true };
}

/**
 * The failure kind for a closed channel. A deliberate normal closure and an
 * unclassified code both end the attempt; the page then waits for the operator.
 */
export function closeFailureKind(close: SocketClose | undefined): SocketFailureKind {
  switch (close?.kind) {
    case 'transient': return 'transient';
    case 'protocol': return 'protocol';
    case 'oversize': return 'oversize';
    default: return 'unknown';
  }
}

/** One record per transport drop, taken at the moment the socket died. */
export type SocketDrop = Readonly<{
  epoch: number;
  code: number | null;
  kind: SocketCloseKind;
  cause: string;
  /** How long the socket had been open. */
  socket_age_ms: number;
  /** How long before the drop the last message arrived; null if none did. */
  ms_since_last_inbound: number | null;
  /** When the drop happened, not when the report reached the host. */
  dropped_at: string;
}>;

/** The fields one drop report carries to the host. */
export function socketDropFields(drop: SocketDrop): Record<string, string | number | boolean | null> {
  return {
    epoch: drop.epoch,
    code: drop.code,
    kind: drop.kind,
    socket_age_ms: drop.socket_age_ms,
    ms_since_last_inbound: drop.ms_since_last_inbound,
    dropped_at: drop.dropped_at,
  };
}
