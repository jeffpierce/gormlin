import { useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { createUIEventReporter } from '../diagnostic/uiEvent';
import { CodexInstallOwner } from './codexInstallState';

export function useCodexInstall(client: HostClient, active: boolean, rediscover: () => Promise<unknown>, surface: 'admin' | 'onboarding' = 'admin') {
  const refresh = useRef(rediscover); refresh.current = rediscover;
  const reporter = useRef<ReturnType<typeof createUIEventReporter>>();
  const owner = useMemo(() => new CodexInstallOwner(client, (event) => reporter.current?.report(event),
    () => { void refresh.current().catch(() => undefined); }, surface), [client, surface]);
  const [observed, setObserved] = useState(() => ({ owner, state: owner.snapshot() }));
  useEffect(() => {
    if (!active) return;
    reporter.current = createUIEventReporter((event) => client.uiEvent(event));
    owner.start((state) => setObserved({ owner, state }));
    return () => { owner.stop(); reporter.current?.dispose(); reporter.current = undefined; };
  }, [active, client, owner]);
  return { ...(observed.owner === owner ? observed.state : owner.snapshot()), open: () => owner.open(), close: () => owner.close(),
    install: () => owner.install(), cancel: () => owner.cancel(), read: () => owner.read() };
}
export type CodexInstallController = ReturnType<typeof useCodexInstall>;
