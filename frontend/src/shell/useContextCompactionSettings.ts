import { useEffect, useState } from 'react';
import type { ContextCompactionSettings, RequestPolicyClient } from '../bridge/requestPolicyWire';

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
    let timer: number | undefined;
    const refresh = async (): Promise<void> => {
      try {
        const config = await client.readConfig();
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
        if (active) timer = window.setTimeout(() => void refresh(), REFRESH_MS);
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
