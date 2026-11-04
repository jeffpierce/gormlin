import { useEffect, useState } from 'react';
import { IdleBackoff, observeReply } from '../bridge/idleBackoff';
import type { ContextCompactionSettings, RequestPolicyClient } from '../bridge/configClient';

const REFRESH_MS = 30_000;

export function useContextCompactionSettings(client?: Pick<RequestPolicyClient, 'readConfig'>) {
  const [settings, setSettings] = useState<ContextCompactionSettings>();
  const [available, setAvailable] = useState(false);

  useEffect(() => {
    if (!client) {
      setSettings(undefined);
      setAvailable(false);
      return undefined;
    }

    let active = true;
    let timer: number | undefined; const idle = new IdleBackoff(REFRESH_MS, 120_000);
    const refresh = async (): Promise<void> => {
      try {
        const config = await client.readConfig();
        observeReply(idle, config.general.context_compaction);
        if (active) {
          setSettings(config.general.context_compaction);
          setAvailable(true);
        }
      } catch {
        if (active) {
          setSettings(undefined);
          setAvailable(false);
        }
      } finally {
        if (active) timer = window.setTimeout(() => void refresh(), idle.delayMs());
      }
    };

    void refresh();
    return () => {
      active = false;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [client]);

  return { settings, available };
}
