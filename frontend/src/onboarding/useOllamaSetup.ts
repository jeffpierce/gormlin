import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { createUIEventReporter } from '../diagnostic/uiEvent';
import { OllamaSetupOwner } from './ollamaSetupState';

interface Entry { readonly owner: OllamaSetupOwner; reporter?: ReturnType<typeof createUIEventReporter>; users: number }
const observations = new WeakMap<HostClient, Entry>();
function entryFor(client: HostClient): Entry {
  const existing = observations.get(client); if (existing) return existing;
  const entry: Entry = { owner: new OllamaSetupOwner(client, (event) => entry.reporter?.report(event)), users: 0 };
  observations.set(client, entry); return entry;
}
/** Admin and onboarding observe one process-local operation on the same client. */
export function useOllamaSetup(client: HostClient) {
  const entry = useMemo(() => entryFor(client), [client]);
  const [observed, setObserved] = useState(() => ({ entry, state: entry.owner.snapshot() }));
  useEffect(() => {
    entry.users += 1; if (!entry.reporter) entry.reporter = createUIEventReporter((event) => client.uiEvent(event));
    const unsubscribe = entry.owner.subscribe((state) => setObserved({ entry, state }));
    return () => { unsubscribe(); entry.users -= 1; if (!entry.users) { entry.reporter?.dispose(); entry.reporter = undefined; } };
  }, [client, entry]);
  return { ...(observed.entry === entry ? observed.state : entry.owner.snapshot()), read: () => entry.owner.read(),
    start: () => entry.owner.start(), cancel: () => entry.owner.cancel() };
}
export type OllamaSetupController = ReturnType<typeof useOllamaSetup>;
