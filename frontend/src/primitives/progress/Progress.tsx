import './Progress.css';

export type MeasuredProgressFact = Readonly<{
  kind: 'measured';
  completed: number;
  total: number;
  unit: string;
}>;

export type MeasuredDurationFact = Readonly<{
  kind: 'measured-duration';
  elapsedMs: number;
  expectedMs?: number;
}>;

export type IndeterminateProgressFact = Readonly<{
  kind: 'indeterminate';
}>;

/**
 * A progress primitive only accepts facts observed by its caller. It does not
 * accept a percentage, an optimistic state, or a duration inferred from work.
 */
export type ProgressFact =
  | MeasuredProgressFact
  | MeasuredDurationFact
  | IndeterminateProgressFact;

export type ProgressProps = Readonly<{
  fact: ProgressFact;
  className?: string;
  'aria-label'?: string;
}>;

type RenderModel =
  | Readonly<{
      state: 'determinate';
      now: number;
      max: number;
      fillPercent: number;
      text: string;
    }>
  | Readonly<{
      state: 'indeterminate';
      text: string;
    }>;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function assertFiniteNonNegative(
  value: unknown,
  fieldName: string,
): asserts value is number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
    throw new TypeError(`${fieldName} must be a finite, non-negative number.`);
  }
}

function assertPositiveFinite(
  value: unknown,
  fieldName: string,
): asserts value is number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0) {
    throw new TypeError(`${fieldName} must be a finite number greater than zero.`);
  }
}

/**
 * Validates the runtime boundary as well as the TypeScript union. Malformed
 * callers are rejected with TypeError rather than being rendered as guesses.
 * In particular, a measured progress fact without a usable total throws.
 */
export function validateProgressFact(fact: ProgressFact): void {
  if (!isRecord(fact) || typeof fact.kind !== 'string') {
    throw new TypeError('A progress fact must declare a supported kind.');
  }

  switch (fact.kind) {
    case 'measured':
      assertFiniteNonNegative(fact.completed, 'Measured progress completed');
      if (
        typeof fact.total !== 'number' ||
        !Number.isFinite(fact.total) ||
        fact.total <= 0
      ) {
        throw new TypeError(
          'A measured progress fact must include a finite total greater than zero.',
        );
      }
      if (fact.completed > fact.total) {
        throw new TypeError(
          'Measured progress completed cannot exceed its total.',
        );
      }
      if (typeof fact.unit !== 'string' || fact.unit.trim().length === 0) {
        throw new TypeError('Measured progress must include a non-empty unit.');
      }
      return;
    case 'measured-duration':
      assertFiniteNonNegative(fact.elapsedMs, 'Measured duration elapsedMs');
      if (fact.expectedMs !== undefined) {
        assertPositiveFinite(fact.expectedMs, 'Measured duration expectedMs');
      }
      return;
    case 'indeterminate':
      return;
    default:
      throw new TypeError('Unsupported progress fact kind.');
  }
}

function formatNumber(value: number): string {
  if (Number.isInteger(value)) {
    return String(value);
  }

  return value.toFixed(2).replace(/\.?(0+)$/, '');
}

function formatMilliseconds(value: number): string {
  return `${formatNumber(value)} ms`;
}

function buildRenderModel(fact: ProgressFact): RenderModel {
  validateProgressFact(fact);

  switch (fact.kind) {
    case 'measured': {
      const percent = (fact.completed / fact.total) * 100;
      return {
        state: 'determinate',
        now: fact.completed,
        max: fact.total,
        fillPercent: percent,
        text: `${formatNumber(percent)}% complete — ${formatNumber(fact.completed)} of ${formatNumber(fact.total)} ${fact.unit}`,
      };
    }
    case 'measured-duration': {
      if (fact.expectedMs === undefined) {
        return {
          state: 'indeterminate',
          text: `indeterminate — ${formatMilliseconds(fact.elapsedMs)} elapsed`,
        };
      }

      const percent = (fact.elapsedMs / fact.expectedMs) * 100;
      return {
        state: 'determinate',
        now: Math.min(fact.elapsedMs, fact.expectedMs),
        max: fact.expectedMs,
        fillPercent: Math.min(percent, 100),
        text: `${formatNumber(percent)}% duration — ${formatMilliseconds(fact.elapsedMs)} of ${formatMilliseconds(fact.expectedMs)}`,
      };
    }
    case 'indeterminate':
      return {
        state: 'indeterminate',
        text: 'indeterminate',
      };
  }
}

export function Progress({ fact, className, 'aria-label': ariaLabel }: ProgressProps) {
  const model = buildRenderModel(fact);
  const classes = ['progress', `progress--${model.state}`, className]
    .filter(Boolean)
    .join(' ');
  const accessibleName = ariaLabel ?? 'Progress';

  return (
    <div className={classes} data-state={model.state}>
      <div
        className="progress__bar"
        role="progressbar"
        aria-label={accessibleName}
        aria-valuetext={model.text}
        {...(model.state === 'determinate'
          ? {
              'aria-valuemin': 0,
              'aria-valuemax': model.max,
              'aria-valuenow': model.now,
            }
          : {})}
      >
        <span
          className={`progress__track progress__track--${model.state}`}
          aria-hidden="true"
        >
          {model.state === 'determinate' && (
            <span
              className="progress__fill"
              style={{ width: `${model.fillPercent}%` }}
            />
          )}
        </span>
        <span className="progress__value">{model.text}</span>
      </div>
    </div>
  );
}

export default Progress;
