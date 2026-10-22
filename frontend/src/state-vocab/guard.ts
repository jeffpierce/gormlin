import { STATE_VOCABULARY, type PresentationState } from './vocabulary';
import type { MeasuredDuration, MeasuredProgress, StateKind } from './types';

export type StateChannelName =
  | 'kind'
  | 'shapeGlyphId'
  | 'colorToken'
  | 'textColorToken'
  | 'word';

export type StateChannelValidation =
  | { readonly accepted: true; readonly state: PresentationState }
  | {
      readonly accepted: false;
      readonly reason: 'not-an-object' | 'missing-channel' | 'unknown-kind' | 'channel-mismatch' | 'invalid-measurement';
      readonly missing: readonly StateChannelName[];
    };

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function isStateKind(value: unknown): value is StateKind {
  return (
    typeof value === 'string' &&
    Object.prototype.hasOwnProperty.call(STATE_VOCABULARY, value)
  );
}

function isMeasuredProgress(value: unknown): value is MeasuredProgress {
  if (!isRecord(value)) return false;
  return (
    typeof value.completed === 'number' &&
    Number.isFinite(value.completed) &&
    value.completed >= 0 &&
    typeof value.total === 'number' &&
    Number.isFinite(value.total) &&
    value.total >= 0 &&
    value.source === 'measured'
  );
}

function isMeasuredDuration(value: unknown): value is MeasuredDuration {
  if (!isRecord(value)) return false;
  return (
    typeof value.durationMs === 'number' &&
    Number.isFinite(value.durationMs) &&
    value.durationMs >= 0 &&
    value.source === 'measured'
  );
}

function hasText(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0;
}

/**
 * Lint-style runtime check for the triple-channel contract. In particular,
 * `{ colorToken: 'var(--color-error)' }` is rejected rather than treated as a
 * presentation state. The canonical definition check also prevents a caller
 * from attaching an unrelated word or glyph to a color.
 */
export function validateStateChannels(value: unknown): StateChannelValidation {
  if (!isRecord(value)) {
    return { accepted: false, reason: 'not-an-object', missing: [] };
  }

  const required: StateChannelName[] = [
    'kind',
    'shapeGlyphId',
    'colorToken',
    'textColorToken',
    'word',
  ];
  const missing = required.filter((name) => !hasText(value[name]));
  if (missing.length > 0) {
    return { accepted: false, reason: 'missing-channel', missing };
  }

  if (!isStateKind(value.kind)) {
    return { accepted: false, reason: 'unknown-kind', missing: [] };
  }

  const expected = STATE_VOCABULARY[value.kind];
  const matchesDefinition =
    value.shapeGlyphId === expected.shapeGlyphId &&
    value.colorToken === expected.colorToken &&
    value.textColorToken === expected.textColorToken &&
    value.word === expected.word;
  if (!matchesDefinition) {
    return { accepted: false, reason: 'channel-mismatch', missing: [] };
  }

  if (value.progress !== undefined && !isMeasuredProgress(value.progress)) {
    return { accepted: false, reason: 'invalid-measurement', missing: [] };
  }
  if (value.duration !== undefined && !isMeasuredDuration(value.duration)) {
    return { accepted: false, reason: 'invalid-measurement', missing: [] };
  }

  // Required channels and optional measurement shapes were checked above.
  return { accepted: true, state: value as unknown as PresentationState };
}

export function assertStateChannels(value: unknown): asserts value is PresentationState {
  const result = validateStateChannels(value);
  if (!result.accepted) {
    throw new Error(`State vocabulary violation: ${result.reason}`);
  }
}

/** Explicit predicate useful to lint callers before throwing at a boundary. */
export function isColorOnlyState(value: unknown): boolean {
  if (!isRecord(value)) return false;
  const hasColor = hasText(value.colorToken) || hasText(value.color);
  const hasShape = hasText(value.shapeGlyphId);
  const hasWord = hasText(value.word);
  return hasColor && !hasShape && !hasWord;
}
