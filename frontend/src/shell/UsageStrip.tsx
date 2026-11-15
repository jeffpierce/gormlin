import type { CSSProperties, ReactElement, ReactNode, RefObject } from 'react';
import '../primitives/focus';
import '../primitives/target-size/target-size.css';
import { Tooltip } from '../primitives/tooltip';
import './UsageStrip.css';

type UsageValue = string | number | undefined;

export interface UsageStripProps {
  readonly composerSettings?: ReactNode;
  /** Host-observed or estimated context token count. */
  readonly contextTokens?: UsageValue;
  /** Context percentage. Undefined leaves the bar indeterminate; the face then shows the count. */
  readonly contextPercent?: UsageValue;
  /** The word the face shows when there is neither a count nor a percentage (never a bare dash). */
  readonly contextFallback?: string;
  readonly contextTooltip?: string;
  readonly contextPending?: boolean;
  readonly contextStale?: boolean;
  /** Percentage uses an estimated input or an unconfirmed planned window; rendered with a ~ prefix. */
  readonly contextEstimated?: boolean;
  /** The host confirmed no provider request has happened in this conversation yet. */
  readonly contextNoRequest?: boolean;
  /** Host window_source; Gormlin's default and the operator's setting are named on the face. */
  readonly contextWindowSource?: string;
  /** Quiet one-time notice about the window source (e.g. Gormlin's default). */
  readonly windowNotice?: string;
  readonly onWindowNoticeDismiss?: () => void;
  /** Host-observed input tokens for today. */
  readonly todayInput?: UsageValue;
  /** Host-observed output tokens for today. */
  readonly todayOutput?: UsageValue;
  /** Today's spend as "<face>; <detail>" (usageStripValues.todayCost). */
  readonly todayCost?: UsageValue;
  /** The word the Today block shows before any totals exist; never a bare dash. */
  readonly todayFallback?: string;
  readonly coverageLabel?: string;
  readonly todayInputPartial?: boolean;
  readonly todayOutputPartial?: boolean;
  readonly todayTooltip?: string;
  /** Host-observed billing lane. */
  readonly lane?: string;
  readonly laneTooltip?: string;
  readonly detailTooltip?: string;
  readonly onUsageDetail: () => void;
  readonly detailButtonRef?: RefObject<HTMLButtonElement>;
  /** False presents the detail trigger as unavailable while preserving its explanation. */
  readonly ready?: boolean;
  /** Compact context and worker controls that share this existing footer row. */
  readonly contextTools?: ReactNode;
}

const EMPTY = '—';

function hasValue(value: UsageValue): boolean {
  if (value === undefined) return false;
  if (typeof value === 'number') return Number.isFinite(value);
  return value.trim() !== '';
}

function supplied(value: UsageValue): string {
  return hasValue(value) ? String(value).trim() : EMPTY;
}

function compactCount(value: UsageValue): string {
  if (typeof value !== 'number') return supplied(value);
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`;
  if (value >= 1_000) return `${(value / 1_000).toFixed(1)}k`;
  return supplied(value);
}

/** Windows the model did not report stay named on the face, not only in the tooltip. */
function windowSourceSuffix(source: string | undefined): string {
  return source === 'gormlin_default' ? ' · default window' : source === 'configured_window' ? ' · your window' : source === 'planned_request' ? ' · planned window' : '';
}

function percentText(value: UsageValue, estimated = false): string {
  if (!hasValue(value)) return EMPTY;
  const raw = supplied(value);
  const text = raw.endsWith('%') ? raw : `${raw}%`;
  return estimated ? `~${text}` : text;
}

function percentValue(value: UsageValue): number | undefined {
  if (!hasValue(value)) return undefined;
  const raw = supplied(value).replace(/%$/, '').trim();
  const parsed = Number.parseFloat(raw);
  if (!Number.isFinite(parsed)) return undefined;
  return Math.max(0, Math.min(100, parsed));
}

/** A bare number is dollars; a word (subscription, unpriced, reading) stands as written; nothing is "unavailable". */
function costText(value: UsageValue): string {
  if (!hasValue(value)) return 'unavailable';
  const raw = supplied(value);
  return /^\d/.test(raw) ? `$${raw}` : raw;
}

/* The strip shows the design's short money form ("$0.00"), or the cost's
 * word (the part before ";"); the full host text (estimate wording,
 * unpriced count, full precision, the reason) stays in the tooltip. */
function compactCostText(value: UsageValue): string {
  const full = costText(value);
  const match = /^(~?)\$(\d+(?:\.\d+)?)/.exec(full);
  if (!match) return full.split(';')[0].trim();
  const amount = Number(match[2]);
  return Number.isFinite(amount) ? `${match[1]}$${amount.toFixed(2)}` : full;
}

function barWidth(value: UsageValue): CSSProperties['width'] {
  const numeric = percentValue(value);
  return numeric === undefined ? '0%' : `${numeric}%`;
}

export function UsageStrip({
  composerSettings,
  contextTokens,
  contextPercent,
  contextFallback,
  contextTooltip,
  contextPending,
  contextStale,
  contextEstimated,
  contextNoRequest,
  contextWindowSource,
  windowNotice,
  onWindowNoticeDismiss,
  todayInput,
  todayOutput,
  todayCost,
  todayFallback,
  todayInputPartial,
  todayOutputPartial,
  todayTooltip,
  lane,
  laneTooltip,
  detailTooltip,
  onUsageDetail,
  detailButtonRef,
  ready = true,
  contextTools,
}: UsageStripProps): ReactElement {
  const contextPercentNumber = percentValue(contextPercent);
  const percentEstimated = contextEstimated || (contextWindowSource === 'planned_request' && contextPercentNumber !== undefined);
  // Neither face is ever a bare dash: a percentage, else the count, else the stated reason.
  const fallback = contextFallback ?? (contextNoRequest ? 'no request yet' : 'unavailable');
  const qualifiers = `${percentEstimated ? ' · estimated' : ''}${windowSourceSuffix(contextWindowSource)}${contextPending ? ' · previous' : ''}${contextStale ? ' · stale' : ''}`;
  const contextLabel = !hasValue(contextTokens) && !hasValue(contextPercent)
    ? `ctx ${fallback}${qualifiers}`
    : `ctx ${hasValue(contextTokens) ? supplied(contextTokens) : ''}${hasValue(contextPercent) ? `${hasValue(contextTokens) ? ' · ' : ''}${percentText(contextPercent, percentEstimated)}` : ''}${qualifiers}`;
  const compactValue = hasValue(contextPercent) ? percentText(contextPercent, percentEstimated)
    : hasValue(contextTokens) ? `${contextEstimated ? '~' : ''}${supplied(contextTokens)}` : fallback;
  const compactLabel = `${compactValue}${qualifiers}`;
  const inputLowerBound = hasValue(todayInput) && todayInputPartial;
  const outputLowerBound = hasValue(todayOutput) && todayOutputPartial;
  const contextHelp = contextTooltip ?? 'Context usage is unavailable until the host can measure a provider request.';
  const todayHelp = todayTooltip ?? 'Today shows host-local input, output, and spend totals across the host account.';
  const laneValue = supplied(lane);
  const laneWord = hasValue(lane) ? `${laneValue} lane` : 'no lane';
  // Totals are a value or the stated word; no-usage days are "↑0 ↓0" (usageStripValues.todayCounts).
  const todayCounts = !hasValue(todayInput) && !hasValue(todayOutput) ? todayFallback ?? 'unavailable'
    : `↑${inputLowerBound ? '≥' : ''}${hasValue(todayInput) ? compactCount(todayInput) : '0'} ↓${outputLowerBound ? '≥' : ''}${hasValue(todayOutput) ? compactCount(todayOutput) : '0'}`;

  return (
    <section className="usage-strip" aria-label="Usage summary">
      {/* One row: the design's chips, then the child-agent roster button (not in
       * the design strip) at the row's end, instead of a row of its own. */}
      {(composerSettings || contextTools) && <div className="usage-strip__settingsRow">
        {composerSettings && <div className="usage-strip__composerSettings" role="group" aria-label="Composer settings">{composerSettings}</div>}
        {contextTools ? <div className="usage-strip__contextTools">{contextTools}</div> : null}
      </div>}
      {windowNotice && <p className="usage-strip__notice" role="status">
        <span>{windowNotice}</span>
        {onWindowNoticeDismiss && <button type="button" className="usage-strip__noticeDismiss target-size gormlin-focus-ring" aria-label="Dismiss context window notice" onClick={onWindowNoticeDismiss}>×</button>}
      </p>}
      <div className="usage-strip__summary">
        <Tooltip className="usage-strip__contextTooltip" content={contextHelp}>
          <span className="usage-strip__context gormlin-focus-ring" role="group" aria-label="Context usage">
            <span
              className="usage-strip__context-bar"
              data-measurement={contextPercentNumber === undefined ? 'unmeasured' : percentEstimated ? 'estimated' : 'observed'}
              role={contextPercentNumber === undefined ? 'status' : 'meter'}
              aria-label="Usable context budget usage"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={contextPercentNumber}
              aria-valuetext={contextHelp}
            >
              <span
                className="usage-strip__context-fill"
                style={{ width: barWidth(contextPercent) }}
                aria-hidden="true"
              />
            </span>
            <span className="usage-strip__mono usage-strip__wideContext" aria-hidden="true">{contextLabel}</span>
            <span className="usage-strip__mono usage-strip__compactContext" aria-hidden="true">{compactLabel}</span>
          </span>
        </Tooltip>

        <span className="usage-strip__divider" aria-hidden="true" />

        <Tooltip className="usage-strip__todayTooltip" content={todayHelp}>
          <span className="usage-strip__today gormlin-focus-ring" role="group" aria-label={`Today's usage totals: ${todayCounts}, ${compactCostText(todayCost)}`}>
            <span aria-hidden="true">Today</span>
            <span className="usage-strip__mono" aria-hidden="true">{todayCounts}</span>
            <span className="usage-strip__cost" aria-hidden="true">{compactCostText(todayCost)}</span>
          </span>
        </Tooltip>

        <Tooltip className="usage-strip__laneTooltip" content={laneTooltip ?? 'The payer details for this chat are unavailable.'}>
          <span className={`usage-strip__lane gormlin-focus-ring${hasValue(lane) ? '' : ' usage-strip__lane--none'}`} role="group" aria-label={hasValue(lane) ? `${laneValue} payer lane` : 'No payer lane'}>
            {hasValue(lane) ? <span className="usage-strip__lane-dot" aria-hidden="true" /> : null}
            <span aria-hidden="true">{laneWord}</span>
          </span>
        </Tooltip>

        <Tooltip className="usage-strip__detailTooltip" content={detailTooltip ?? `Usage detail opens a fuller usage view. ${todayHelp}`}>
          <button
            ref={detailButtonRef}
            className="usage-strip__detail target-size gormlin-focus-ring"
            type="button"
            aria-disabled={!ready}
            aria-label="Usage detail"
            onClick={onUsageDetail}
          >
            <span className="usage-strip__detailLabel" aria-hidden="true">Usage detail
              <svg aria-hidden="true" focusable="false" viewBox="0 0 12 12" width="11" height="11"><path d="M2.6 4.4 6 7.8l3.4-3.4" /></svg>
            </span>
            <span className="usage-strip__compactTotals" aria-hidden="true">{todayCounts} · {compactCostText(todayCost)}</span>
          </button>
        </Tooltip>
      </div>
    </section>
  );
}

export default UsageStrip;
