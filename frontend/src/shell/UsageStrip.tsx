import type { CSSProperties, ReactElement, ReactNode, RefObject } from 'react';
import '../primitives/focus';
import '../primitives/target-size/target-size.css';
import './UsageStrip.css';

type UsageValue = string | number | undefined;

export interface UsageStripProps {
  readonly composerSettings?: ReactNode;
  /** Host-observed context token count. Undefined is rendered as an honest empty. */
  readonly contextTokens?: UsageValue;
  /** Host-observed context percentage. Undefined leaves the meter indeterminate. */
  readonly contextPercent?: UsageValue;
  readonly contextDetail?: string;
  readonly contextPending?: boolean;
  /** Estimated from the last request on a different model; rendered with a ~ prefix. */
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
  /** Host-observed cost for today. */
  readonly todayCost?: UsageValue;
  readonly coverageLabel?: string;
  readonly todayInputPartial?: boolean;
  readonly todayOutputPartial?: boolean;
  /** Host-observed billing lane. */
  readonly lane?: string;
  readonly laneDetail?: string;
  readonly asOf?: string;
  readonly onUsageDetail: () => void;
  readonly detailButtonRef?: RefObject<HTMLButtonElement>;
  /** False disables the detail trigger while the host is unavailable. */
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
  return source === 'gormlin_default' ? ' · default window' : source === 'configured_window' ? ' · your window' : '';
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

function costText(value: UsageValue): string {
  if (!hasValue(value)) return '$—';
  const raw = supplied(value);
  return raw.startsWith('$') || raw.startsWith('~') || /estimate unavailable/i.test(raw) ? raw : `$${raw}`;
}

/* The strip shows the design's short money form ("$0.00"); the full host
 * text (estimate wording, unpriced count, full precision) stays in the
 * accessible label and the title. */
function compactCostText(value: UsageValue): string {
  const full = costText(value);
  const match = /^(~?)\$(\d+(?:\.\d+)?)/.exec(full);
  if (!match) return full;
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
  contextDetail,
  contextPending,
  contextEstimated,
  contextNoRequest,
  contextWindowSource,
  windowNotice,
  onWindowNoticeDismiss,
  todayInput,
  todayOutput,
  todayCost,
  todayInputPartial,
  todayOutputPartial,
  lane,
  laneDetail,
  onUsageDetail,
  detailButtonRef,
  asOf,
  ready = true,
  contextTools,
}: UsageStripProps): ReactElement {
  const contextPercentNumber = percentValue(contextPercent);
  const contextLabel = !hasValue(contextTokens) && !hasValue(contextPercent)
    ? contextNoRequest ? 'ctx no request yet' : 'ctx unknown'
    : `ctx ${supplied(contextTokens)}${hasValue(contextPercent) ? ` · ${percentText(contextPercent, contextEstimated)}` : ''}${contextEstimated ? ' · estimated' : ''}${windowSourceSuffix(contextWindowSource)}${contextPending ? ' · previous' : ''}`;
  const inputLowerBound = hasValue(todayInput) && todayInputPartial;
  const outputLowerBound = hasValue(todayOutput) && todayOutputPartial;
  const todayLabel = `Today input ${inputLowerBound ? 'at least ' : ''}${supplied(todayInput)}, output ${outputLowerBound ? 'at least ' : ''}${supplied(todayOutput)} ${costText(todayCost)}`;
  const laneValue = supplied(lane);
  const laneWord = hasValue(lane) ? `${laneValue} lane` : laneValue;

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
        <span className="usage-strip__context" aria-label={contextDetail ?? contextLabel}>
          <span
            className="usage-strip__context-bar"
            data-measurement={contextPercentNumber === undefined ? 'unknown' : contextEstimated ? 'estimated' : 'observed'}
            role={contextPercentNumber === undefined ? 'status' : 'meter'}
            aria-label="Usable context budget usage"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={contextPercentNumber}
            aria-valuetext={contextDetail ?? contextLabel}
          >
            <span
              className="usage-strip__context-fill"
              style={{ width: barWidth(contextPercent) }}
              aria-hidden="true"
            />
          </span>
          <span className="usage-strip__mono usage-strip__wideContext" title={contextDetail ?? 'Context occupancy is unavailable until the host observes request usage for this conversation.'} aria-hidden="true">{contextLabel}</span>
          <span className="usage-strip__mono usage-strip__compactContext" title={contextDetail ?? contextLabel} aria-hidden="true">{contextNoRequest && !hasValue(contextPercent) ? 'no request yet' : percentText(contextPercent, contextEstimated)}</span>
        </span>

        <span className="usage-strip__divider" aria-hidden="true" />

        <span className="usage-strip__today" role="status" aria-label={`${todayLabel} · host local day`} title={`Host local calendar day${asOf ? ` · as of ${asOf}` : ''} · ${costText(todayCost)}`}>
          <span aria-hidden="true">Today</span>
          <span className="usage-strip__mono" aria-hidden="true">
            ↑{inputLowerBound ? '≥' : ''}{compactCount(todayInput)} ↓{outputLowerBound ? '≥' : ''}{compactCount(todayOutput)}
          </span>
          <span className="usage-strip__cost" aria-hidden="true">{compactCostText(todayCost)}</span>
        </span>

        <span
          className="usage-strip__lane"
          role="status"
          aria-label={hasValue(lane) ? `Billing lane intent: ${laneValue}${laneDetail ? ` · ${laneDetail}` : ''}` : 'Billing lane intent unavailable'}
          title={laneDetail ?? undefined}
        >
          {hasValue(lane) ? <span className="usage-strip__lane-dot" aria-hidden="true" /> : null}
          <span aria-hidden="true">{laneWord}</span>
        </span>

        <button
          ref={detailButtonRef}
          className="usage-strip__detail target-size gormlin-focus-ring"
          type="button"
          disabled={!ready}
          aria-label={ready ? `Usage detail. ${todayLabel}` : 'Usage detail: host not ready'}
          title={ready ? `Usage detail · ${todayLabel}${laneDetail ? ` · ${laneDetail}` : ''}` : undefined}
          onClick={onUsageDetail}
        >
          <span className="usage-strip__detailLabel" aria-hidden="true">Usage detail
            <svg aria-hidden="true" focusable="false" viewBox="0 0 12 12" width="11" height="11"><path d="M2.6 4.4 6 7.8l3.4-3.4" /></svg>
          </span>
          <span className="usage-strip__compactTotals" aria-hidden="true">↑{inputLowerBound ? '≥' : ''}{compactCount(todayInput)} ↓{outputLowerBound ? '≥' : ''}{compactCount(todayOutput)} · {compactCostText(todayCost)}</span>
        </button>
      </div>
    </section>
  );
}

export default UsageStrip;
