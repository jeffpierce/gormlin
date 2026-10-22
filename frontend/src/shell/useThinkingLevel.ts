import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';

export interface ThinkingLevelState {
  /** Raw native effort token or provider_default, or null before the first successful read. */
  readonly thinkingLevel: string | null;
  /** Set when the last read attempt failed; the previous thinkingLevel (if any) is retained. */
  readonly error: string | null;
  /** Re-reads the durable config. Callers do not need to await it. */
  readonly refresh: () => void;
}

/**
 * The composer's Effort chip has no per-message or per-binding source: the
 * reasoning effort actually sent at admission is the durable General
 * setting `thinking_level` (contracts/catalog/request-policy.v1.md;
 * internal/message/authority.go reads cfg.ReasoningEffort into
 * generalSettings.ThinkingLevel). That value lives on ConfigView.general,
 * read through the same RequestPolicyClient.readConfig() Admin's General
 * panel uses to display/edit it — not pushed on HostReady or any event, so
 * this hook re-reads it explicitly rather than inventing a live value.
 */
export function useThinkingLevel(client: HostClient, ready: boolean): ThinkingLevelState {
  const [thinkingLevel, setThinkingLevel] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const generation = useRef(0);

  const load = useCallback(() => {
    if (!ready) return;
    const attempt = ++generation.current;
    client.readConfig().then((config) => {
      if (generation.current !== attempt) return;
      setThinkingLevel(config.general.thinking_level || null);
      setError(null);
    }).catch(() => {
      if (generation.current !== attempt) return;
      setError('unavailable');
    });
  }, [client, ready]);

  useEffect(() => { load(); }, [load]);

  return { thinkingLevel, error, refresh: load };
}
