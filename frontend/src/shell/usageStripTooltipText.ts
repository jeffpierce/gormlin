import type { ContextCompactionSettings } from '../bridge/configClient';
import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';

function tokenCount(value: number | null | undefined): string | undefined {
  return value === null || value === undefined || !Number.isFinite(value)
    ? undefined
    : Math.trunc(value).toLocaleString();
}

function percentage(value: number | null | undefined): string | undefined {
  if (value === null || value === undefined || !Number.isFinite(value)) return undefined;
  return `${Number((value * 100).toFixed(2)).toLocaleString()}%`;
}

function localTime(value: string | null | undefined): string | undefined {
  if (!value) return undefined;
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? value : date.toLocaleString();
}

export interface ContextStripTooltipOptions {
  readonly measurement?: ContextWindowMeasurement;
  readonly settings?: ContextCompactionSettings;
  readonly settingsAvailable: boolean;
  readonly noRequest?: boolean;
  readonly startupZero?: boolean;
  readonly selectionMismatch?: boolean;
  readonly stale?: boolean;
  readonly pending?: boolean;
  readonly asOf?: string | null;
}

export function contextStripTooltipText(options: ContextStripTooltipOptions): string {
  const { measurement, settings, settingsAvailable } = options;
  const used = tokenCount(measurement?.input_tokens);
  const window = tokenCount(measurement?.window_tokens);
  const reserve = tokenCount(measurement?.reserve_tokens);
  const usable = tokenCount(measurement?.usable_tokens);
  const percent = measurement?.input_tokens !== null && measurement?.input_tokens !== undefined
    && measurement.usable_tokens !== null && measurement.usable_tokens > 0
    ? percentage(measurement.input_tokens / measurement.usable_tokens) : undefined;
  const parts: string[] = [];

  if (options.startupZero) {
    parts.push('This new conversation has no completed provider request yet. The displayed zero means no usage has been measured; it does not include a count of the system instructions or tools.');
  } else if (options.noRequest) {
    parts.push('No provider request has completed in this conversation yet, so there is no measured context count.');
  } else if (options.selectionMismatch) {
    parts.push('There is no context reading for the selected conversation and model. The previous reading belongs to a different selection.');
  } else if (used && usable && percent) {
    parts.push(`Context: ${used} of ${usable} usable tokens for this model (${percent}).`);
  } else {
    parts.push('The context percentage is unavailable because the host does not have both a complete input count and a usable context limit.');
  }

  if (window && reserve && usable) {
    parts.push(`The context window used for this budget is ${window} tokens. The reserve is ${reserve} tokens: ${window} − ${reserve} = ${usable} usable tokens.`);
  } else {
    parts.push('The context window or reserve is unavailable, so the usable context limit cannot be fully explained.');
  }

  if (measurement?.status === 'estimated') {
    parts.push('This is an estimate from an earlier request because the selected model has no matching usage measurement; actual input for this model is missing.');
  } else if (used) {
    parts.push('The input count is what the host measured for the latest completed provider request. It can include the system prompt, tool definitions, and conversation so far; the host receives one combined count and cannot split those parts out.');
  }

  if (options.stale) {
    const time = localTime(options.asOf);
    parts.push(`This is the last good reading${time ? ` from ${time}` : ''}; the latest usage refresh failed, so newer activity may be missing.`);
  }
  if (options.pending) parts.push('A newer request is still running, so this reading may change when that request finishes.');

  if (settingsAvailable && settings) {
    parts.push(`With the current settings, Gormlin recommends compaction at or above ${percentage(settings.warn_at)} of usable context. Automatic summarizing starts only after usage goes above ${percentage(settings.hard_at)} of usable context.`);
  } else {
    parts.push('The configured warning and automatic-summarizing thresholds are unavailable because the current settings could not be read.');
  }
  return parts.join(' ');
}

export interface TodayStripTooltipOptions {
  readonly input?: number;
  readonly output?: number;
  readonly inputMissingAttempts?: number;
  readonly outputMissingAttempts?: number;
  readonly cost?: string;
  readonly pricedAttempts?: number;
  readonly unpricedAttempts?: number;
  /** From the host's window valuation; undefined when no valuation was read. */
  readonly apiAttempts?: number;
  readonly subscriptionAttempts?: number;
  /** Every provider request today, priced or not. */
  readonly totalAttempts?: number;
  readonly stale?: boolean;
  readonly asOf?: string | null;
}

export function todayStripTooltipText(options: TodayStripTooltipOptions): string {
  const input = tokenCount(options.input);
  const output = tokenCount(options.output);
  const inputMissing = options.inputMissingAttempts ?? 0;
  const outputMissing = options.outputMissingAttempts ?? 0;
  const parts = [
    `Today follows this Gormlin host's local calendar day. These totals cover all conversations and provider accounts on this host, not only the selected chat.`,
    input ? `Input: ${input} reported${inputMissing > 0 ? ` (partial; ${inputMissing} requests had no input count)` : ''}.` : `Input total unavailable${inputMissing > 0 ? `; ${inputMissing} requests had no input count` : ''}.`,
    output ? `Output: ${output} reported${outputMissing > 0 ? ` (partial; ${outputMissing} requests had no output count)` : ''}.` : `Output total unavailable${outputMissing > 0 ? `; ${outputMissing} requests had no output count` : ''}.`,
  ];

  const priced = options.pricedAttempts ?? 0;
  const unpriced = options.unpricedAttempts ?? 0;
  const shownCost = options.cost?.replace(/;\s*\d+\s+unpriced$/i, '');
  if (priced > 0) {
    parts.push(`Spend is shown as ${shownCost ?? 'an estimated amount'}. It is an estimate for ${priced} priced API requests${unpriced > 0 ? `; ${unpriced} requests had no available price` : ''}, not a confirmed billed amount. Local or subscription usage may have no cost evidence.`);
  } else if (shownCost) {
    parts.push(`Spend is shown as ${shownCost}. No supported API price is available for today's usage, so this is not a confirmed billed amount and unpriced does not mean free or $0.00.`);
  } else if (options.apiAttempts === 0 && (options.totalAttempts ?? 0) > 0) {
    // No metered API request today: there is no API spend to price, which is not a pricing failure.
    const total = options.totalAttempts ?? 0;
    const subscription = Math.min(options.subscriptionAttempts ?? 0, total);
    const other = total - subscription;
    const split = other === 0 ? `${total === 1 ? 'It' : `All ${total}`} ran on a subscription plan, which has no per-request price.`
      : subscription > 0 ? `${subscription} ran on a subscription plan, which has no per-request price; the other ${other} used a local model or never reached a provider.`
        : `${total === 1 ? 'It' : 'They'} used a local model or never reached a provider.`;
    parts.push(`No API spend today: none of today's ${total} provider ${total === 1 ? 'request' : 'requests'} used a metered API account. ${split}`);
  } else {
    parts.push('Spend is unpriced, not a confirmed billed amount. No supported API price is available for today\'s usage, so unpriced does not mean free or $0.00.');
  }

  if (options.stale) {
    const time = localTime(options.asOf);
    parts.push(`These are the last good totals${time ? ` from ${time}` : ''}; the latest refresh failed, so newer activity may be missing.`);
  }
  return parts.join(' ');
}

export function laneStripTooltipText(lane?: string, account?: string, billingLane?: string): string {
  if (!lane || !account || !billingLane) {
    return 'The payer details for this chat are unavailable because the current account and billing lane could not both be confirmed.';
  }
  return `${lane} is the configured payer lane for this chat, using the ${billingLane} billing lane on the ${account} account. This describes the selected setup; it does not confirm what has been billed.`;
}

export function usageDetailTooltipText(todayTooltip: string, ready: boolean): string {
  const readyText = ready
    ? 'Usage detail opens the fuller usage view, with breakdowns by provider, agent, and conversation, plus date and account filters.'
    : 'When the host is connected, Usage detail opens the fuller usage view, with breakdowns by provider, agent, and conversation.';
  return `${readyText} ${todayTooltip}`;
}
