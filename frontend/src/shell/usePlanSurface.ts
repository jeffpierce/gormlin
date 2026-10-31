import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationPlanState } from '../bridge/planWire';
import type { PermissionTier, ResolvedPermissionTier } from '../bridge/permissionTierProjection';
import { approveBlockedReason, type PlanSurface } from './planSurface';

/** Re-read cadence while an operation is live; the read also follows every transcript change. */
const LIVE_REFRESH_MS = 3000;
const messageOf = (cause: unknown): string => cause instanceof Error ? cause.message : 'The host could not be reached.';

/**
 * The conversation's plan and todo facts, read from the host (they are
 * transcript lines there, so a restart shows the same cards). Re-read when the
 * transcript changes and, while an operation is live, on a bounded cadence so a
 * Codex plan update reaches the checklist.
 */
export function usePlanSurface(client: HostClient, ready: boolean, conversationId: string | undefined, revision: string, live: boolean,
  accessTier: ResolvedPermissionTier | null, defaultTier: PermissionTier | null, send: (text: string) => string | null): PlanSurface {
  const [loaded, setLoaded] = useState<{ readonly id: string | undefined; readonly state: ConversationPlanState | null; readonly error: string | null }>(
    { id: conversationId, state: null, error: null });
  const epoch = useRef(0);
  const refresh = useCallback(async () => {
    if (!ready || !conversationId) return;
    const mine = epoch.current;
    try {
      const state = await client.planState(conversationId);
      if (epoch.current === mine) setLoaded({ id: conversationId, state, error: null });
    } catch (cause) {
      if (epoch.current === mine) setLoaded((prior) => ({ id: conversationId, state: prior.id === conversationId ? prior.state : null,
        error: `Plan and todo state could not be read: ${messageOf(cause)}` }));
    }
  }, [client, ready, conversationId]);
  useEffect(() => { epoch.current += 1; }, [conversationId]);
  useEffect(() => { void refresh(); }, [refresh, revision]);
  useEffect(() => {
    if (!live) return;
    const timer = window.setInterval(() => { void refresh(); }, LIVE_REFRESH_MS);
    return () => window.clearInterval(timer);
  }, [live, refresh]);

  const mine = loaded.id === conversationId;
  const state = mine ? loaded.state : null;
  const decide = useCallback(async (input: Parameters<PlanSurface['decide']>[0]) => {
    if (!conversationId) throw new Error('There is no conversation to decide this plan in.');
    const blocked = approveBlockedReason(accessTier, state?.return_tier, defaultTier);
    if (input.decision === 'approve' && blocked) throw new Error(blocked);
    const moves = input.decision === 'approve' && accessTier?.tier === 'plan';
    const decided = await client.decidePlan({ conversation_id: conversationId, tool_call_id: input.toolCallId, decision: input.decision,
      ...(input.editedPlan === undefined ? {} : { edited_plan: input.editedPlan }), ...(input.reason === undefined ? {} : { reason: input.reason }),
      config_revision: moves && accessTier ? accessTier.config_revision : null });
    await refresh();
    return decided;
  }, [client, conversationId, accessTier, defaultTier, state?.return_tier, refresh]);

  return useMemo(() => ({ conversationId, state, error: mine ? loaded.error : null, accessTier, defaultTier,
    approveBlocked: approveBlockedReason(accessTier, state?.return_tier, defaultTier), decide, send }),
  [conversationId, state, mine, loaded.error, accessTier, defaultTier, decide, send]);
}
