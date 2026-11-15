import { useEffect, useMemo, useState } from 'react';
import { flushSync } from 'react-dom';
import type { OllamaSetupConsent, OllamaSetupJob, OllamaSetupResource } from '../bridge/onboardingLocalClient';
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
/** Admin and onboarding share observation; the host retains accepted setup jobs. */
export function useOllamaSetup(client: HostClient) {
  const entry = useMemo(() => entryFor(client), [client]);
  const [observed, setObserved] = useState(() => ({ entry, state: entry.owner.snapshot() }));
  useEffect(() => {
    entry.users += 1; if (!entry.reporter) entry.reporter = createUIEventReporter((event) => client.uiEvent(event));
    const unsubscribe = entry.owner.subscribe((state, urgent) => { if (urgent) flushSync(() => setObserved({ entry, state })); else setObserved({ entry, state }); });
    return () => { unsubscribe(); entry.users -= 1; if (!entry.users) { entry.reporter?.dispose(); entry.reporter = undefined; } };
  }, [client, entry]);
  return { ...(observed.entry === entry ? observed.state : entry.owner.snapshot()), read: () => entry.owner.read(), review: () => entry.owner.review(),
    start: (consent: OllamaSetupConsent) => entry.owner.start(consent), cancel: () => entry.owner.cancel(),
    readJobs: (cursor?: string) => entry.owner.readJobs(cursor), acknowledgeJob: (job: OllamaSetupJob) => entry.owner.acknowledgeJob(job),
    retryJobPersistence: (job: OllamaSetupJob) => entry.owner.retryJobPersistence(job),
    recoverJobProcess: (job: OllamaSetupJob, resource: OllamaSetupResource) => entry.owner.recoverJobProcess(job, resource),
    checkOwnedProcessCleanup: (job: OllamaSetupJob, resource: OllamaSetupResource) => entry.owner.checkOwnedProcessCleanup(job, resource),
    recoverPreviousPending: (kind: 'start' | 'cancel', token: number) => entry.owner.recoverPreviousPending(kind, token),
    reviewOtherPending: () => entry.owner.reviewOtherPending(),
    prepareNewAttemptAfterReview: () => entry.owner.prepareNewAttemptAfterReview(),
    acknowledgeUnconfirmedStart: () => entry.owner.acknowledgeUnconfirmedStart() };
}
export type OllamaSetupController = ReturnType<typeof useOllamaSetup>;
