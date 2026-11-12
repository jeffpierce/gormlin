import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';

export type WindowChoice = '' | 'price_line' | 'full';

export interface WindowChoiceOption {
  readonly value: 'price_line' | 'full';
  readonly label: string;
}

/** The two lines to offer, or null when the current model has no price line to choose around. */
export function windowChoiceOptions(measurement: ContextWindowMeasurement | undefined): readonly WindowChoiceOption[] | null {
  const tier = measurement?.window_price_tier_tokens, limit = measurement?.window_model_limit_tokens;
  if (tier === undefined || limit === undefined) return null;
  return [
    { value: 'price_line', label: `Compact at ${tier.toLocaleString()} tokens (standard price)` },
    { value: 'full', label: `Use the full ${limit.toLocaleString()} tokens (higher price past ${tier.toLocaleString()})` },
  ];
}

/** What is in force: the conversation's own choice, else whatever the host measured under the account setting. */
export function windowChoiceInForce(choice: string, measurement: ContextWindowMeasurement | undefined): 'price_line' | 'full' {
  if (choice === 'price_line' || choice === 'full') return choice;
  return measurement?.window_long_context_opt_in ? 'full' : 'price_line';
}

export function windowChoiceHint(choice: string): string {
  return choice === 'price_line' || choice === 'full' ? 'Chosen for this conversation.' : 'Following this account’s setting.';
}

export function windowChoiceAnnouncement(value: 'price_line' | 'full', options: readonly WindowChoiceOption[]): string {
  return `Context window: ${options.find((option) => option.value === value)?.label ?? value}`;
}
