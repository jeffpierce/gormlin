import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { CompatProbeReport } from '../bridge/generated/providers.gen';
import { subscribePushedRead } from '../bridge/stateTopic';
import { publishProviderModelInvalidation } from '../bridge/providerModelInvalidationEvents';
import { adminErrorText } from './adminErrorText';

const storageKey = (accountID: string) => `gormlin.probe.command.${accountID}`;
const pendingReplies = new Set<string>(); // survives component remount, not host/page restart
const replyListeners = new Set<(id: string) => void>();
const activeReport = (report: CompatProbeReport | null) =>
  report?.save_state === 'queued' || report?.save_state === 'running' || report?.save_state === 'pending';
function rememberedCommand(accountID: string): string | null {
  try { return sessionStorage.getItem(storageKey(accountID)); } catch { return null; }
}

/** Register identity before sending. Only retained host outcomes establish settlement. */
export function useProbeOutcome(client: HostClient, accountID: string, refresh: () => Promise<unknown>,
  setError: (message: string | null) => void) {
  const [report, setReport] = useState<CompatProbeReport | null>(null);
  const [commandID, setCommandID] = useState<string | null>(() => rememberedCommand(accountID));
  const [readVersion, setReadVersion] = useState(0);
  const [checking, setChecking] = useState(!!commandID);
  const refreshed = useRef<string | null>(null);
  const current = useRef({ accountID, commandID });
  current.current = { accountID, commandID };
  const refreshRef = useRef(refresh);
  refreshRef.current = refresh;
  const shown = report?.account_id === accountID ? report : null;
  const active = checking || (!!commandID && pendingReplies.has(commandID)) || activeReport(shown);
  useEffect(() => {
    const remembered = rememberedCommand(accountID);
    setReport(null); setCommandID(remembered); setChecking(!!remembered); refreshed.current = null;
  }, [accountID]);
  useEffect(() => {
    const completed = (id: string) => {
      if (current.current.accountID === accountID && current.current.commandID === id) setReadVersion((value) => value + 1);
    };
    replyListeners.add(completed);
    return () => { replyListeners.delete(completed); };
  }, [accountID]);
  useEffect(() => {
    if (!commandID) return;
    let alive = true;
    const isCurrent = () => alive && current.current.commandID === commandID && current.current.accountID === accountID;
    const stop = subscribePushedRead(client, 'provider.probe', async () => {
      try {
        const outcome = await client.readProviderProbeOutcome(commandID, accountID);
        if (!isCurrent() || outcome.command_id !== commandID || outcome.account_id !== accountID) return;
        if (!outcome.available || !outcome.report) {
          // An initial read can beat command registration. The awaiting caller
          // forces another read on reply/error; no paid command is retried.
          if (pendingReplies.has(commandID)) return;
          setChecking(false);
          setReport((previous) => previous?.command_id === commandID
            ? { ...previous, save_state: 'unavailable', save_cause: 'outcome_not_retained' } : null);
          setError('The status of this probe is unavailable. Temporary history may have expired or the host restarted; no new probe was run.');
          return;
        }
        const observed = outcome.report;
        if (observed.command_id !== commandID || observed.account_id !== accountID) return;
        setReport(observed); setChecking(false); setError(null);
        if (observed.save_state === 'saved' && refreshed.current !== commandID) {
          refreshed.current = commandID;
          publishProviderModelInvalidation({ cause: 'compat_dialect_probed', accountId: accountID, configurationRevision: observed.saved_revision ?? 0 });
          try { await refreshRef.current(); }
          catch (cause) { if (isCurrent()) setError(adminErrorText(cause, 'Probe observations were saved, but refreshing the account view failed.')); }
        }
      } catch (cause) {
        if (isCurrent()) setError(adminErrorText(cause, 'The probe status could not be read. Completion is not confirmed; no new probe was run.'));
      }
    }, { scope: commandID, minGapMs: 200 });
    return () => { alive = false; stop(); };
  }, [client, accountID, commandID, readVersion, setError]);
  const isCurrent = (id: string) => current.current.accountID === accountID && current.current.commandID === id;
  const begin = (): string | null => {
    if (active || (current.current.commandID && pendingReplies.has(current.current.commandID))) return null;
    const id = crypto.randomUUID();
    pendingReplies.add(id);
    current.current = { accountID, commandID: id };
    setReport(null); setCommandID(id); setChecking(true);
    try { sessionStorage.setItem(storageKey(accountID), id); } catch { /* the current page still retains identity */ }
    return id;
  };
  const settled = (id: string) => {
    pendingReplies.delete(id);
    // Read the latest authority even after transport timeout. An older reply
    // must not overwrite a newer pushed settlement or another command/account.
    for (const listener of replyListeners) listener(id);
  };
  const refreshStatus = () => setReadVersion((value) => value + 1);
  return { report: shown, active, begin, settled, isCurrent, refreshStatus, hasCommand: !!commandID };
}
