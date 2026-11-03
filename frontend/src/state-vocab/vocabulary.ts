import { indicator, text } from '../tokens';
import type {
  ActionableBoundaryWord,
  Section96StateKind,
  StateDefinitionMap,
  StateKind,
  StateMeasurements,
  TaskStatusKind,
} from './types';

export const TASK_STATUS_KINDS = [
  'running',
  'holding',
  'completed',
  'failed',
  'gated',
  'cancelled',
  'pending',
] as const satisfies readonly TaskStatusKind[];

export const SECTION_9_6_KINDS = [
  'loading',
  'no-data',
  'empty',
  'failed',
  'stale',
  'denied',
  'accepted',
  'applied',
  'partly-applied',
  'not-applied',
  'saved',
  'hot-applied',
  'temporarily-degraded',
  'unavailable',
  'reconnecting',
  'creating',
  'interrupted',
  'zero-usage-progress',
] as const satisfies readonly Section96StateKind[];

const ACTIVITY = {
  colorToken: indicator.running,
  textColorToken: text.state.running,
} as const;

const ERROR = {
  colorToken: indicator.failed,
  textColorToken: text.state.failed,
} as const;

const NEUTRAL = {
  colorToken: indicator.pending,
  textColorToken: text.state.pending,
} as const;

const SUCCESS = {
  colorToken: indicator.completed,
  textColorToken: text.state.completed,
} as const;

const WARNING = {
  colorToken: indicator.holding,
  textColorToken: text.state.holding,
} as const;

/**
 * One definition per semantic state. The seven task glyph geometries come
 * from the reference StatusIcon contract; section-9.6 states reuse them but
 * never collapse their typed kind or actionable word.
 */
export const STATE_VOCABULARY = {
  pending: { kind: 'pending', shapeGlyphId: 'hollow-circle', ...NEUTRAL, word: 'pending' },
  running: { kind: 'running', shapeGlyphId: 'bullseye', ...ACTIVITY, word: 'running' },
  holding: { kind: 'holding', shapeGlyphId: 'pause-square', ...WARNING, word: 'holding' },
  completed: { kind: 'completed', shapeGlyphId: 'check-disc', ...SUCCESS, word: 'completed' },
  failed: { kind: 'failed', shapeGlyphId: 'x-disc', ...ERROR, word: 'failed' },
  gated: { kind: 'gated', shapeGlyphId: 'dashed-lock', ...WARNING, word: 'gated' },
  cancelled: { kind: 'cancelled', shapeGlyphId: 'cancelled-disc', ...NEUTRAL, word: 'cancelled' },
  loading: { kind: 'loading', shapeGlyphId: 'bullseye', ...ACTIVITY, word: 'loading' },
  'no-data': { kind: 'no-data', shapeGlyphId: 'hollow-circle', ...NEUTRAL, word: 'no data' },
  empty: { kind: 'empty', shapeGlyphId: 'hollow-circle', ...NEUTRAL, word: 'empty' },
  stale: { kind: 'stale', shapeGlyphId: 'pause-square', ...WARNING, word: 'stale' },
  denied: { kind: 'denied', shapeGlyphId: 'dashed-lock', ...ERROR, word: 'denied' },
  accepted: { kind: 'accepted', shapeGlyphId: 'check-disc', ...ACTIVITY, word: 'accepted' },
  applied: { kind: 'applied', shapeGlyphId: 'check-disc', ...SUCCESS, word: 'applied' },
  'partly-applied': { kind: 'partly-applied', shapeGlyphId: 'warning-triangle', ...WARNING, word: 'partly applied' },
  'not-applied': { kind: 'not-applied', shapeGlyphId: 'x-disc', ...ERROR, word: 'not applied' },
  saved: { kind: 'saved', shapeGlyphId: 'check-disc', ...SUCCESS, word: 'saved' },
  'hot-applied': { kind: 'hot-applied', shapeGlyphId: 'check-disc', ...SUCCESS, word: 'hot-applied' },
  'temporarily-degraded': {
    kind: 'temporarily-degraded',
    shapeGlyphId: 'warning-triangle',
    ...WARNING,
    word: 'temporarily degraded',
  },
  unavailable: { kind: 'unavailable', shapeGlyphId: 'x-disc', ...ERROR, word: 'unavailable' },
  reconnecting: { kind: 'reconnecting', shapeGlyphId: 'bullseye', ...ACTIVITY, word: 'reconnecting' },
  creating: { kind: 'creating', shapeGlyphId: 'bullseye', ...ACTIVITY, word: 'creating' },
  interrupted: { kind: 'interrupted', shapeGlyphId: 'warning-triangle', ...WARNING, word: 'interrupted' },
  'zero-usage-progress': {
    kind: 'zero-usage-progress',
    shapeGlyphId: 'hollow-circle',
    ...NEUTRAL,
    word: 'zero usage/progress',
  },
  healthy: { kind: 'healthy', shapeGlyphId: 'check-disc', ...SUCCESS, word: 'healthy' },
} as const satisfies StateDefinitionMap;

/** Compatibility name for consumers that call the table definitions. */
export const STATE_DEFINITIONS = STATE_VOCABULARY;

export type PresentationState = {
  [K in StateKind]: (typeof STATE_VOCABULARY)[K] & StateMeasurements;
}[StateKind];

export type StateOf<K extends StateKind> = Extract<PresentationState, { readonly kind: K }>;

export type PendingState = StateOf<'pending'>;
export type RunningState = StateOf<'running'>;
export type HoldingState = StateOf<'holding'>;
export type CompletedState = StateOf<'completed'>;
export type FailedState = StateOf<'failed'>;
export type GatedState = StateOf<'gated'>;
export type CancelledState = StateOf<'cancelled'>;
export type LoadingState = StateOf<'loading'>;
export type NoDataState = StateOf<'no-data'>;
export type EmptyState = StateOf<'empty'>;
export type StaleState = StateOf<'stale'>;
export type DeniedState = StateOf<'denied'>;
export type AcceptedState = StateOf<'accepted'>;
export type AppliedState = StateOf<'applied'>;
export type SavedState = StateOf<'saved'>;
export type HotAppliedState = StateOf<'hot-applied'>;
export type TemporarilyDegradedState = StateOf<'temporarily-degraded'>;
export type UnavailableState = StateOf<'unavailable'>;
export type ReconnectingState = StateOf<'reconnecting'>;
export type CreatingState = StateOf<'creating'>;
export type InterruptedState = StateOf<'interrupted'>;
export type ZeroUsageProgressState = StateOf<'zero-usage-progress'>;
export type HealthyState = StateOf<'healthy'>;

/** No named packet state was left undefined; each state names what was observed. */
export const PENDING_VOCABULARY_ENTRIES = [] as const;

/**
 * Construct a frozen state while copying only explicitly measured fields.
 * The cast is limited to the mapped, compile-time keyed definition table.
 */
export function stateFor<K extends StateKind>(
  kind: K,
  measurements?: StateMeasurements,
): StateOf<K> {
  const definition = STATE_VOCABULARY[kind];
  const state = measurements === undefined ? definition : { ...definition, ...measurements };
  return Object.freeze(state) as unknown as StateOf<K>;
}

export function stateWord(state: PresentationState): ActionableBoundaryWord {
  return state.word;
}
