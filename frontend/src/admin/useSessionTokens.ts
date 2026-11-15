import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { subscribeStateTopic } from '../bridge/stateTopic';
import type { UsageHistoryReply, UsageSessionBudget, UsageSessionReplayCoverage } from '../bridge/generated/usage.gen';
import { sessionBudgetText, sessionReplayText } from '../usage/sessionBudgetText';
import { adminErrorText } from './adminErrorText';

export interface SessionTokens {
  readonly rows: ReadonlyMap<string, UsageSessionBudget>;
  readonly total: number;
  readonly budget: number;
  readonly replay: UsageSessionReplayCoverage;
  readonly asOf: string;
}

/** A pushed config/finalization update refreshes idle conversations too. */
export function useSessionTokens(client: HostClient) {
  const [tokens, setTokens] = useState<SessionTokens | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [announcement, setAnnouncement] = useState('Reading session usage.');
  const lastStanding = useRef('');
  const generation = useRef(0);
  const live = useRef(false);
  const load = useCallback(async () => {
    const request = ++generation.current;
    setLoading(true);
    try {
      const reply: UsageHistoryReply = await client.usageHistory(30);
      if (!live.current || request !== generation.current) return;
      setTokens({ rows: new Map(reply.sessions.map((s) => [s.conversation_id, s])), total: reply.sessions_total,
        budget: reply.budget_tokens, replay: reply.session_replay_coverage, asOf: reply.budget_as_of });
      setError(null);
      const standing = JSON.stringify([reply.budget_tokens, reply.sessions, reply.session_replay_coverage]);
      if (lastStanding.current !== standing) {
        lastStanding.current = standing;
        setAnnouncement(`Session budget standing updated at ${new Date(reply.budget_as_of).toLocaleTimeString()}.`);
      }
    } catch (cause) {
      if (live.current && request === generation.current) {
        setError(adminErrorText(cause, 'Session token usage readback failed.'));
        lastStanding.current = '';
        setAnnouncement('Session usage refresh failed. Any retained readings are not current.');
      }
    } finally {
      if (live.current && request === generation.current) setLoading(false);
    }
  }, [client]);
  useEffect(() => {
    live.current = true;
    const stop = subscribeStateTopic(client, 'usage', () => { void load(); });
    void load();
    return () => { live.current = false; generation.current++; stop(); };
  }, [client, load]);
  const stale = tokens !== null && (error !== null || loading);
  const status = error !== null ? tokens ? `Session usage is stale; retaining the reading from ${new Date(tokens.asOf).toLocaleString()}.` : 'Session usage is unavailable.'
    : loading ? tokens ? 'Refreshing session usage; retained readings are not current yet.' : 'Reading session usage.'
      : tokens ? 'Session budget standing updated.' : '';
  return { tokens, error, stale, status, announcement, reload: load };
}

/** The same evidence-aware wording as Usage, with explicit stale qualification. */
export function sessionTokenText(tokens: SessionTokens | null, conversationId: string, stale = false): string {
  if (!tokens) return 'Tokens: unavailable until a reading succeeds.';
  const prefix = stale ? 'Retained, not current. ' : '';
  const row = tokens.rows.get(conversationId);
  if (!row) {
    const missing = !tokens.replay.complete ? `Usage unavailable. ${sessionReplayText(tokens.replay)}`
      : tokens.total > tokens.rows.size ? `Not among the ${tokens.rows.size} largest known subtotals of ${tokens.total} conversations; usage may be recorded.`
        : 'No finalized provider requests recorded.';
    return prefix + missing;
  }
  const text = sessionBudgetText(row, tokens.budget);
  return `${prefix}${text.tokens}. ${tokens.budget > 0 ? `${text.percent} of ${tokens.budget.toLocaleString()} budget. ` : ''}${text.standing}. ${text.evidence}`;
}
