import { createContext, useContext } from 'react';
import type { ConversationPlanState, GoalStep, PlanDecided } from '../bridge/generated/plan.gen';
import type { PermissionTier, ResolvedPermissionTier } from '../bridge/permissionTierProjection';

export interface PlanDecisionInput {
  readonly toolCallId: string;
  readonly decision: 'approve' | 'reject' | 'stop_recovery';
  readonly editedPlan?: string;
  readonly editedObjective?: string;
  readonly editedSteps?: readonly GoalStep[];
  readonly reason?: string;
  readonly recreateMissingGoal?: boolean;
}

/** What a Plan card needs from the chat surface it sits in. */
export interface PlanSurface {
  readonly conversationId: string | undefined;
  readonly state: ConversationPlanState | null;
  readonly accessTier: ResolvedPermissionTier | null;
  readonly defaultTier: PermissionTier | null;
  /** Why Approve cannot move this conversation out of Plan, or null. */
  readonly approveBlocked: string | null;
  /** The objective of the conversation's current goal, which approving a plan replaces; null when it has none. */
  readonly replacesGoal: string | null;
  readonly decide: (input: PlanDecisionInput) => Promise<PlanDecided>;
  /** Sends the agent a message; null when the composer refused it. */
  readonly send: (text: string) => string | null;
}

export const PlanSurfaceContext = createContext<PlanSurface | null>(null);

export function useSurroundingPlan(): PlanSurface | null {
  return useContext(PlanSurfaceContext);
}

/** Approve returns the conversation to the tier it had before Plan. When the
 * tier comes from the default (no override to clear), nothing could move it. */
export function approveBlockedReason(accessTier: ResolvedPermissionTier | null, returnTier: string | undefined,
  defaultTier: PermissionTier | null): string | null {
  if (accessTier?.tier !== 'plan' || returnTier === undefined || returnTier !== '') return null;
  if (accessTier.source !== 'conversation' || defaultTier === 'plan') {
    return 'This conversation is in Plan because of its default tier. Choose Project or Full in Access, then approve the plan.';
  }
  return null;
}
