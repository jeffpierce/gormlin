import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationPlanState } from '../bridge/generated/plan.gen';
import type { PermissionTier, ResolvedPermissionTier } from '../bridge/permissionTierProjection';
import { approveBlockedReason, type PlanSurface } from './planSurface';

/** Re-read cadence while an operation is live; the read also follows every transcript change. */

/**
 * The conversation's plan facts, read from the host (they are transcript lines
 * there, so a restart shows the same cards). Re-read when the transcript
 * changes and, while an operation is live, on a bounded cadence. A failed
 * background read keeps the last observed state and renders nothing. The step
 * checklist belongs to the goal an approval creates (see useActiveGoal).
 */
export function usePlanSurface(client: HostClient, ready: boolean, conversationId: string | undefined, revision: string, live: boolean,
  accessTier: ResolvedPermissionTier | null, defaultTier: PermissionTier | null, send: (text: string) => string | null, onDecided: () => void, replacesGoal: string | null): PlanSurface {
  const [loaded, setLoaded] = useState<{ readonly id: string | undefined; readonly state: ConversationPlanState | null }>(
    { id: conversationId, state: null });
  const epoch = useRef(0);
  const activeConversation = useRef(conversationId);
  activeConversation.current = conversationId;
  const refresh = useCallback(async () => {
    if (!ready || !conversationId || activeConversation.current !== conversationId) return;
    const mine = epoch.current;
    try {
      const state = await client.planState(conversationId);
      if (epoch.current === mine && activeConversation.current === conversationId) setLoaded({ id: conversationId, state });
    } catch {
      // A failed background read keeps the last observed plan; the bridge already logged the cause.
    }
  }, [client, ready, conversationId]);
  useEffect(() => { epoch.current += 1; }, [conversationId]);
  useEffect(() => { void refresh(); }, [refresh, revision]);
  useEffect(() => {
    if (!live || !conversationId) return;
    // Plan state is facts appended to the conversation, so any write to it can have moved the plan.
    return subscribePushedRead(client, 'conversation.activity', refresh, { scope: conversationId, minGapMs: 1000 });
  }, [client, conversationId, live, refresh]);

  const mine = loaded.id === conversationId;
  const state = mine ? loaded.state : null;
  const decide = useCallback(async (input: Parameters<PlanSurface['decide']>[0]) => {
    if (!conversationId) throw new Error('There is no conversation to decide this plan in.');
    const blocked = approveBlockedReason(accessTier, state?.return_tier, defaultTier);
    const recovering = state?.plans.some((p) => p.tool_call_id === input.toolCallId && p.approval && !p.approval.complete && !p.approval.abandoned);
    if (input.decision === 'approve' && !recovering && blocked) throw new Error(blocked);
    const moves = input.decision === 'approve' && accessTier?.tier === 'plan';
    try {
    const decided = await client.decidePlan({ conversation_id: conversationId, tool_call_id: input.toolCallId, decision: input.decision,
      ...(input.editedPlan === undefined ? {} : { edited_plan: input.editedPlan }),
      ...(input.editedObjective === undefined ? {} : { edited_objective: input.editedObjective }),
      ...(input.editedSteps === undefined ? {} : { edited_steps: input.editedSteps }), ...(input.reason === undefined ? {} : { reason: input.reason }),
      recreate_missing_goal: input.recreateMissingGoal,
      config_revision: moves && accessTier ? accessTier.config_revision : null });
    return decided;
    } finally { if (activeConversation.current === conversationId) { await refresh(); onDecided(); } }
  }, [client, conversationId, accessTier, defaultTier, state, refresh, onDecided]);

  return useMemo(() => ({ conversationId, state, accessTier, defaultTier,
    approveBlocked: approveBlockedReason(accessTier, state?.return_tier, defaultTier), replacesGoal, decide, send }),
  [conversationId, state, accessTier, defaultTier, replacesGoal, decide, send]);
}
