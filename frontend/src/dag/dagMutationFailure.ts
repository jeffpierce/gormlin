const definitiveCodes = new Set(['ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONVERSATION-BUSY', 'ERR-BINDING-MISSING', 'ERR-BINDING-AMBIGUOUS', 'ERR-MODEL-SELECTION-HOLD', 'ERR-ADMISSION-QUEUE-FULL', 'ERR-COMMIT-CONFLICT', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID', 'ERR-AGENT-DISABLED', 'ERR-AGENT-UNAVAILABLE']);

// A failed create is either settled (the host definitively refused it, so there is nothing to send again) or open: no
// answer, or an answer that could not confirm the run. An open create is sent again with the same command id, which
// the host dedupes, so it cannot make the run twice. Nothing holds it back.
export function classifyDAGMutationFailure(error: unknown): 'settled' | 'retry' {
  const code = typeof error === 'object' && error !== null && !Array.isArray(error) ? (error as Record<string, unknown>).code : undefined;
  return typeof code === 'string' && definitiveCodes.has(code) ? 'settled' : 'retry';
}
