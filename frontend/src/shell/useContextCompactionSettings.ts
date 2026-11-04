import { useEffect, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import type { ContextCompactionSettings, RequestPolicyClient } from '../bridge/configClient';

export function useContextCompactionSettings(client?: Pick<RequestPolicyClient, 'readConfig'> & Pick<HostClient, 'subscribeEvents' | 'uiEvent'>) {
  const [settings, setSettings] = useState<ContextCompactionSettings>();
  const [available, setAvailable] = useState(false);

  useEffect(() => {
    if (!client) {
      setSettings(undefined);
      setAvailable(false);
      return undefined;
    }

    let active = true;
    // The settings are read once and again whenever the host applies a new configuration revision.
    const stop = subscribePushedRead(client, 'config', async (): Promise<void> => {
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
      }
    });
    return () => {
      active = false;
      stop();
    };
  }, [client]);

  return { settings, available };
}
