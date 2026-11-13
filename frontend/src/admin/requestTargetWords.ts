import type { RequestTarget } from '../bridge/configClient';

// Words for a policy target's wire tokens (providerconfig billing classes, seam
// execution modes), so the policy pages show no raw token.
const BILLING_WORDS: Readonly<Record<string, string>> = { subscription: 'Subscription', 'metered-api': 'Metered', local: 'Local' };

/** A billing class in words; empty for a class the host does not define. */
export const billingClassWord = (intendedClass: string): string => BILLING_WORDS[intendedClass] ?? '';

const modeWord = (mode: RequestTarget['execution_mode']): string => mode === 'native_agent' ? 'Native agent' : '';

/** One route-and-model choice: model label, account, and the native-agent mode when it applies. */
export const requestTargetChoice = (target: RequestTarget): string =>
  [target.label, target.account_label, modeWord(target.execution_mode)].filter(Boolean).join(' · ');

/** The scope line under the choice: account, billing class and the native-agent mode when it applies. */
export const requestTargetScope = (target: RequestTarget): string =>
  [target.account_label, billingClassWord(target.scope.intended_class), modeWord(target.execution_mode)].filter(Boolean).join(' · ');
