import { useCallback, useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { UsageHistoryReply, UsageSessionBudget } from '../bridge/generated/usage.gen';
import { adminErrorText } from './adminErrorText';

export interface SessionTokens {
  readonly rows: ReadonlyMap<string, UsageSessionBudget>;
  /** Conversations with recorded tokens; more than rows.size means only the busiest are listed. */
  readonly total: number;
  readonly budget: number;
}

/**
 * Per-conversation input-plus-output tokens against the session budget, from
 * the usage authority (the same figures Usage shows). The host lists only the
 * busiest conversations, so total names how many it holds.
 */
export function useSessionTokens(client: HostClient) {
  const [tokens, setTokens] = useState<SessionTokens | null>(null);
  const [error, setError] = useState<string | null>(null);
  const load = useCallback(async () => {
    try {
      const reply: UsageHistoryReply = await client.usageHistory(30);
      setTokens({ rows: new Map(reply.sessions.map((s) => [s.conversation_id, s])), total: reply.sessions_total, budget: reply.budget_tokens });
      setError(null);
    } catch (cause) { setError(adminErrorText(cause, 'Session token usage readback failed.')); }
  }, [client]);
  useEffect(() => { void load(); }, [load]);
  return { tokens, error, reload: load };
}

/** The one line a conversation shows for its tokens and budget standing. */
export function sessionTokenText(tokens: SessionTokens | null, conversationId: string): string {
  if (!tokens) return 'Tokens: reading…';
  const row = tokens.rows.get(conversationId);
  if (!row) return tokens.total > tokens.rows.size ? `Tokens: not among the ${tokens.rows.size} busiest of ${tokens.total} conversations` : 'Tokens: none recorded';
  const base = `Tokens: ${row.tokens.toLocaleString()}`;
  return tokens.budget > 0 ? `${base} of ${tokens.budget.toLocaleString()} budget (${row.percent}%)` : `${base} (no session budget set)`;
}
