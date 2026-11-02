import { useCallback, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { COMPAT_PRESETS, compatProblem, type CompatConnect, type CompatHostKind, type CompatPriceSource } from '../bridge/compatConnect';
import type { OnboardingAPIKeyReply } from '../bridge/onboardingAPIKeyWire';
import { apiKeyMetadata } from '../onboarding/apiKeyMetadata';
import { useOnboardingAPIKeys } from '../onboarding/useOnboardingAPIKeys';
import { connectionCancelLine } from '../bridge/providerConnectionCancel';
import { adminErrorText } from './adminErrorText';
import { enrollmentFailureLine } from './providerAddAccount';
import { hostCauseWords } from './compatHostWords';

const PROVIDER = 'openai-compat' as const;

export interface CompatFormValues {
  readonly kind: CompatHostKind; readonly displayName: string; readonly baseURL: string; readonly priceSource: CompatPriceSource;
  readonly inputPrice: string; readonly outputPrice: string;
}
const fromPreset = (kind: CompatHostKind): CompatFormValues => {
  const preset = COMPAT_PRESETS.find((p) => p.kind === kind) ?? COMPAT_PRESETS[0];
  return { kind, displayName: kind === 'custom' ? '' : preset.label, baseURL: preset.baseURL, priceSource: preset.priceSource, inputPrice: '', outputPrice: '' };
};
export function compatBlock(v: CompatFormValues): CompatConnect {
  return { base_url: v.baseURL.trim(), host_kind: v.kind, display_name: v.displayName.trim(), price_source: v.priceSource,
    ...(v.priceSource === 'operator' ? { operator_input_per_million: v.inputPrice.trim(), operator_output_per_million: v.outputPrice.trim() } : {}) };
}

/** One Add-an-OpenAI-compatible-host session. The key lives only in the shared key hook and is cleared on success. */
export function useCompatConnect(client: HostClient, refreshTopology: () => Promise<unknown>) {
  const apiKeys = useOnboardingAPIKeys(client.connectOnboardingAPIKey, false, client.cancelOnboardingAPIKey);
  const [values, setValues] = useState<CompatFormValues>(() => fromPreset('openrouter'));
  const [failure, setFailure] = useState<string | null>(null);
  const [success, setSuccess] = useState<OnboardingAPIKeyReply | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const key = apiKeys.value(PROVIDER);
  const status = apiKeys.status(PROVIDER);
  const connecting = status === 'connecting' || status === 'confirming';
  const problem = useMemo(() => compatProblem(compatBlock(values)), [values]);

  // Any edit starts a new connection intent: the key hook keeps a prior request for retries, so drop it.
  const edited = useCallback((next: CompatFormValues) => {
    if (connecting) return;
    const held = key;
    apiKeys.setValue(PROVIDER, ''); apiKeys.setValue(PROVIDER, held);
    setValues(next); setFailure(null); setSuccess(null); setNote(null);
  }, [apiKeys, connecting, key]);
  const choosePreset = useCallback((kind: CompatHostKind) => edited(fromPreset(kind)), [edited]);
  const change = useCallback((patch: Partial<CompatFormValues>) => edited({ ...values, ...patch }), [edited, values]);
  const setKey = useCallback((value: string) => { if (!connecting) { apiKeys.setValue(PROVIDER, value); setFailure(null); setNote(null); } }, [apiKeys, connecting]);

  const canConnect = !connecting && key.length > 0 && problem === undefined;
  const connect = useCallback(async (): Promise<boolean> => {
    if (!canConnect) return false;
    setFailure(null); setSuccess(null); setNote(null);
    const base = apiKeyMetadata(PROVIDER);
    const name = values.displayName.trim();
    try {
      const reply = await apiKeys.connect(PROVIDER, { ...base, account_label: `${name} · API key`, billing_lane_label: `${name} — metered API`,
        route_label: `${name} API`, compat: compatBlock(values) });
      setSuccess(reply);
      void refreshTopology().catch(() => undefined);
      return true;
    } catch (cause) {
      const text = cause instanceof Error ? cause.message : '';
      setFailure(hostCauseWords(text) !== text ? `${hostCauseWords(text)}.` : enrollmentFailureLine(cause) || adminErrorText(cause, 'Not confirmed'));
      return false;
    }
  }, [apiKeys, canConnect, refreshTopology, values]);
  const cancel = useCallback(async () => {
    try { setNote(connectionCancelLine(await apiKeys.cancel(PROVIDER))); }
    catch (cause) { setNote(`Cancellation was not confirmed: ${adminErrorText(cause, 'Not confirmed')}`); }
  }, [apiKeys]);
  return { values, choosePreset, change, key, setKey, problem, canConnect, connecting, connect, cancel, failure, success, note, status };
}
export type CompatConnectController = ReturnType<typeof useCompatConnect>;
