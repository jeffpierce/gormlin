import type { CssToken, TaskStatus } from '../tokens';

/** Shared presentation vocabulary types. */

export type TaskStatusKind = TaskStatus;

/** The states explicitly distinguished by implementation-plan section 9.6. */
export type Section96StateKind =
  | 'loading'
  | 'no-data'
  | 'empty'
  | 'failed'
  | 'stale'
  | 'denied'
  | 'accepted'
  | 'applied'
  | 'partly-applied'
  | 'not-applied'
  | 'saved'
  | 'hot-applied'
  | 'temporarily-degraded'
  | 'unavailable'
  | 'reconnecting'
  | 'creating'
  | 'interrupted'
  | 'zero-usage-progress';

export type StateKind =
  | TaskStatusKind
  | Section96StateKind
  | 'healthy';

/** The word rendered at an actionable state boundary; never omit it. */
export type ActionableBoundaryWord =
  | 'running'
  | 'holding'
  | 'completed'
  | 'failed'
  | 'gated'
  | 'cancelled'
  | 'pending'
  | 'loading'
  | 'no data'
  | 'empty'
  | 'stale'
  | 'denied'
  | 'accepted'
  | 'applied'
  | 'partly applied'
  | 'not applied'
  | 'saved'
  | 'hot-applied'
  | 'temporarily degraded'
  | 'unavailable'
  | 'reconnecting'
  | 'creating'
  | 'interrupted'
  | 'zero usage/progress'
  | 'healthy';

/**
 * IDs understood by the planned StatusIcon primitive. New semantic states
 * reuse these established glyph geometries; their words and colors remain
 * distinct channels.
 */
export type ShapeGlyphId =
  | 'bullseye'
  | 'pause-square'
  | 'check-disc'
  | 'x-disc'
  | 'dashed-lock'
  | 'cancelled-disc'
  | 'hollow-circle'
  | 'warning-triangle';

/**
 * A typed CSS-variable reference from the shared token package. Indicator and
 * word tokens are both carried so a consumer cannot cross the contrast tiers.
 */
export type SemanticColorToken = CssToken;

/** Progress is copied from an observed producer; no percentage is derived. */
export interface MeasuredProgress {
  readonly completed: number;
  readonly total: number;
  readonly source: 'measured';
}

/** Duration is copied from an observed producer; elapsed time is not inferred. */
export interface MeasuredDuration {
  readonly durationMs: number;
  readonly source: 'measured';
}

export interface StateMeasurements {
  readonly progress?: MeasuredProgress;
  readonly duration?: MeasuredDuration;
}

export interface StateDefinition {
  readonly kind: StateKind;
  readonly shapeGlyphId: ShapeGlyphId;
  /** Indicator token for glyphs, borders, and other non-text marks. */
  readonly colorToken: SemanticColorToken;
  /** AAA token for the rendered state word. */
  readonly textColorToken: SemanticColorToken;
  readonly word: ActionableBoundaryWord;
}

export type StateDefinitionFor<K extends StateKind> = StateDefinition & {
  readonly kind: K;
};

export type StateDefinitionMap = {
  readonly [K in StateKind]: StateDefinitionFor<K>;
};

export interface MeasurementFacts {
  readonly progress?: MeasuredProgress;
  readonly duration?: MeasuredDuration;
}
