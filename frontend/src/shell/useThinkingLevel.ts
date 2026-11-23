import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { subscribePushedRead } from '../bridge/stateTopic';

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
 * setting `thinking_level` (internal/message/authority.go reads cfg.ReasoningEffort into
 * generalSettings.ThinkingLevel). That value lives on ConfigView.general,
 * read through the same RequestPolicyClient.readConfig() Admin's General
 * panel uses to display/edit it. The host pushes the config topic on every applied
 * revision, so this hook re-reads it then (a change from another window or surface included).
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

  // Reads once now and again on every pushed config revision.
  useEffect(() => subscribePushedRead(client, 'config', async () => load()), [client, load]);

  return { thinkingLevel, error, refresh: load };
}
