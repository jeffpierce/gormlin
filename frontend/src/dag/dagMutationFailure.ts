const definitiveCodes = new Set(['ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONVERSATION-BUSY', 'ERR-BINDING-MISSING', 'ERR-BINDING-AMBIGUOUS', 'ERR-MODEL-SELECTION-HOLD', 'ERR-ADMISSION-QUEUE-FULL', 'ERR-COMMIT-CONFLICT', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID', 'ERR-AGENT-DISABLED', 'ERR-AGENT-UNAVAILABLE']);

// Create replay cannot currently recover the original receipt. A missing or
// explicitly unconfirmed response stays held until its saved state is resolved.
export function classifyDAGMutationFailure(kind: 'create' | 'control', error: unknown): 'settled' | 'retry' | 'hold' {
  const code = typeof error === 'object' && error !== null && !Array.isArray(error) ? (error as Record<string, unknown>).code : undefined;
  if (kind === 'create' && (code === 'ERR-DAG-CREATE-UNCONFIRMED' || typeof code !== 'string' || !definitiveCodes.has(code))) return 'hold';
  return typeof code === 'string' && definitiveCodes.has(code) ? 'settled' : 'retry';
}
