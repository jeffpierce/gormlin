import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGLogExportReceipt, DAGRunSnapshot } from '../bridge/generated/dag.gen';

const messageOf = (cause: unknown) => typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string'
  ? cause.message : 'The transition-log export failed.';

// Export publishes the run's retained log and shows where it went. Each click is
// its own request; nothing is retained between clicks.
export function useDAGLogExport(client: HostClient, run: DAGRunSnapshot | undefined) {
  const [receipt, setReceipt] = useState<DAGLogExportReceipt | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const life = useRef({ mounted: false, epoch: 0, runID: run?.run_id });
  life.current.runID = run?.run_id;
  useLayoutEffect(() => {
    life.current.mounted = true;
    life.current.epoch++;
    setReceipt(null); setBusy(false); setNotice(''); setError(null);
    return () => { life.current.mounted = false; life.current.epoch++; };
  }, [run?.run_id]);
  const exportLog = useCallback(() => {
    if (!run || busy) return;
    const epoch = life.current.epoch;
    const live = () => life.current.mounted && life.current.epoch === epoch;
    setBusy(true); setError(null); setNotice('');
    client.exportDAGLog({ command_id: crypto.randomUUID(), run_id: run.run_id }).then((reply) => {
      if (!live()) return;
      setReceipt(reply); setNotice(`Transition log exported for revision ${reply.run_revision}.`);
    }).catch((cause: unknown) => {
      if (live()) setError(messageOf(cause));
    }).finally(() => { if (live()) setBusy(false); });
  }, [client, run, busy]);
  const copyPath = useCallback(() => {
    const saved = receipt ?? run?.log_export;
    if (!saved || saved.run_id !== run?.run_id) return;
    const epoch = life.current.epoch;
    const write = navigator.clipboard?.writeText(saved.path);
    if (!write) { setError('Clipboard access is unavailable.'); return; }
    write.then(() => { if (life.current.epoch === epoch) { setError(null); setNotice('Log path copied.'); } })
      .catch((cause: unknown) => { if (life.current.epoch === epoch) setError(`Could not copy the log path. ${messageOf(cause)} The recorded path remains below for reference.`); });
  }, [receipt, run]);
  const hostReceipt = run?.log_export;
  const scopedHost = hostReceipt?.run_id === run?.run_id ? hostReceipt : null;
  return { receipt: receipt ?? scopedHost, busy, error, notice, exportLog, copyPath };
}
