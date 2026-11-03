import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { compatProblem, type CompatConnect, type CompatHostKind, type CompatPriceSource } from '../bridge/compatConnect';
import type { APIKeyConnectReply, CompatPreset } from '../bridge/generated/providers.gen';
import { apiKeyMetadata } from '../onboarding/apiKeyMetadata';
import { useOnboardingAPIKeys } from '../onboarding/useOnboardingAPIKeys';
import { connectionCancelLine } from '../bridge/providerConnectionCancel';
import { adminErrorText } from './adminErrorText';
import { enrollmentFailureLine } from './providerAddAccount';
import { hostCauseWords } from './compatHostWords';
import { useCompatPresets } from './useCompatPresets';

const PROVIDER = 'openai-compat' as const;

export interface CompatFormValues {
  readonly kind: CompatHostKind; readonly displayName: string; readonly baseURL: string; readonly priceSource: CompatPriceSource;
  readonly inputPrice: string; readonly outputPrice: string;
}
const fromPreset = (kind: CompatHostKind, presets: readonly CompatPreset[] | null): CompatFormValues => {
  const preset = presets?.find((p) => p.kind === kind);
  return { kind, displayName: kind === 'custom' || !preset ? '' : preset.label, baseURL: preset?.base_url ?? '',
    priceSource: preset?.price_source ?? 'unpriced', inputPrice: '', outputPrice: '' };
};
export function compatBlock(v: CompatFormValues): CompatConnect {
  return { base_url: v.baseURL.trim(), host_kind: v.kind, display_name: v.displayName.trim(), price_source: v.priceSource,
    ...(v.priceSource === 'operator' ? { operator_input_per_million: v.inputPrice.trim(), operator_output_per_million: v.outputPrice.trim() } : {}) };
}

/**
 * One Add-an-OpenAI-compatible-host session, shared by Admin and first run. The key lives only in the shared key
 * hook and is cleared on success. `step` names the first-run step; when set, each attempt reports a receipt line.
 */
export function useCompatConnect(client: HostClient, refreshTopology: () => Promise<unknown>, step?: string) {
  const apiKeys = useOnboardingAPIKeys(client.connectOnboardingAPIKey, false, client.cancelOnboardingAPIKey);
  const { presets, failure: presetFailure, retry: retryPresets } = useCompatPresets(client);
  const [values, setValues] = useState<CompatFormValues>(() => fromPreset('openrouter', null));
  const touched = useRef(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [success, setSuccess] = useState<APIKeyConnectReply | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const key = apiKeys.value(PROVIDER);
  const status = apiKeys.status(PROVIDER);
  const connecting = status === 'connecting' || status === 'confirming';
  const problem = useMemo(() => compatProblem(compatBlock(values)), [values]);
  // Presets arrive after mount; until the person edits, the form takes the host's values for the kind it shows.
  useEffect(() => { if (presets && !touched.current) setValues((old) => fromPreset(old.kind, presets)); }, [presets]);

  // Any edit starts a new connection intent: the key hook keeps a prior request for retries, so drop it.
  const edited = useCallback((next: CompatFormValues) => {
    if (connecting) return;
    touched.current = true;
    const held = key;
    apiKeys.setValue(PROVIDER, ''); apiKeys.setValue(PROVIDER, held);
    setValues(next); setFailure(null); setSuccess(null); setNote(null);
  }, [apiKeys, connecting, key]);
  const choosePreset = useCallback((kind: CompatHostKind) => { if (presets) edited(fromPreset(kind, presets)); }, [edited, presets]);
  const change = useCallback((patch: Partial<CompatFormValues>) => edited({ ...values, ...patch }), [edited, values]);
  const setKey = useCallback((value: string) => { if (!connecting) { apiKeys.setValue(PROVIDER, value); setFailure(null); setNote(null); } }, [apiKeys, connecting]);

  const canConnect = !connecting && presets !== null && key.length > 0 && problem === undefined;
  const receipt = useCallback((level: 'info' | 'warn', outcome: string, cause?: string) => {
    if (step === undefined) return;
    void client.uiEvent({ level, event: 'onboarding.compat_connect', surface: 'onboarding', ...(cause ? { cause } : {}),
      fields: { step, host_kind: values.kind, outcome } }).catch(() => undefined);
  }, [client, step, values.kind]);
  const connect = useCallback(async (): Promise<APIKeyConnectReply | null> => {
    if (!canConnect) return null;
    setFailure(null); setSuccess(null); setNote(null);
    const base = apiKeyMetadata(PROVIDER);
    const name = values.displayName.trim();
    receipt('info', 'started');
    try {
      const reply = await apiKeys.connect(PROVIDER, { ...base, account_label: `${name} · API key`, billing_lane_label: `${name} — metered API`,
        route_label: `${name} API`, compat: compatBlock(values) });
      setSuccess(reply);
      receipt('info', 'connected');
      void refreshTopology().catch(() => undefined);
      return reply;
    } catch (cause) {
      const text = cause instanceof Error ? cause.message : '';
      const words = hostCauseWords(text) !== text ? `${hostCauseWords(text)}.` : enrollmentFailureLine(cause) || adminErrorText(cause, 'Not confirmed');
      setFailure(words);
      receipt('warn', 'failed', words);
      return null;
    }
  }, [apiKeys, canConnect, receipt, refreshTopology, values]);
  const cancel = useCallback(async () => {
    try { setNote(connectionCancelLine(await apiKeys.cancel(PROVIDER))); receipt('info', 'cancel_requested'); }
    catch (cause) { setNote(`Cancellation was not confirmed: ${adminErrorText(cause, 'Not confirmed')}`); }
  }, [apiKeys, receipt]);
  return { values, presets, presetFailure, retryPresets, choosePreset, change, key, setKey, problem, canConnect, connecting, connect, cancel, failure, success, note, status };
}
export type CompatConnectController = ReturnType<typeof useCompatConnect>;
