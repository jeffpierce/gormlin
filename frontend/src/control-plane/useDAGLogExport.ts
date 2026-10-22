import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGLogExportCommand, DAGLogExportReceipt, DAGRunSnapshot } from '../bridge/dagWire';

export interface PendingDAGLogExport extends DAGLogExportCommand { readonly principal_id: string }
const keyFor = (principal: string, runID: string) => `gormlin.dag-log-export.pending.v1:${encodeURIComponent(principal)}:${encodeURIComponent(runID)}`;
const messageOf = (cause: unknown) => typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string'
  ? cause.message : 'The transition-log export outcome is unknown; the exact command was retained.';
const definitive = (cause: unknown) => typeof cause === 'object' && cause !== null && 'code' in cause
  && ['ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-GENERATION-STALE'].includes(String(cause.code));
type Stored = { pending: PendingDAGLogExport | null; raw: string | null; blocked: boolean };
function readPending(principal: string, runID: string): Stored {
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(keyFor(principal, runID));
    if (raw === null) return { pending: null, raw, blocked: false };
    if (raw.length > 4096) throw new Error('bound');
    const value: unknown = JSON.parse(raw);
    if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('shape');
    const x = value as Record<string, unknown>;
    const allowed = ['principal_id', 'command_id', 'run_id', 'expected_run_revision'];
    if (Object.keys(x).some((name) => !allowed.includes(name)) || allowed.some((name) => !(name in x))
      || typeof x.command_id !== 'string' || !x.command_id || x.command_id.length > 256
      || !Number.isSafeInteger(x.expected_run_revision) || (x.expected_run_revision as number) < 1
      || x.principal_id !== principal || x.run_id !== runID) throw new Error('shape');
    return { pending: x as unknown as PendingDAGLogExport, raw, blocked: false };
  } catch { return { pending: null, raw, blocked: true }; }
}
function retire(command: PendingDAGLogExport, raw: string | null): boolean {
  try {
    const key = keyFor(command.principal_id, command.run_id);
    if (raw === null || localStorage.getItem(key) !== raw) return false;
    localStorage.removeItem(key);
    return localStorage.getItem(key) === null;
  } catch { return false; }
}
function wire(command: DAGLogExportCommand): DAGLogExportCommand {
  return { command_id: command.command_id, run_id: command.run_id, expected_run_revision: command.expected_run_revision };
}

export function useDAGLogExport(client: HostClient, run: DAGRunSnapshot | undefined) {
  const principal = client.lastReady()?.endpoint?.principal_id ?? '';
  const [pending, setPending] = useState<PendingDAGLogExport | null>(null);
  const [receipt, setReceipt] = useState<DAGLogExportReceipt | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const [blocked, setBlocked] = useState(false);
  const scope = useRef({ principal, run });
  scope.current = { principal, run };
  const life = useRef({ mounted: false, epoch: 0 });
  const flight = useRef<object | null>(null);
  const stored = useRef<Stored>({ pending: null, raw: null, blocked: false });
  const localReceipt = useRef<DAGLogExportReceipt | null>(null);
  useLayoutEffect(() => {
    life.current.mounted = true;
    life.current.epoch++;
    flight.current = null;
    stored.current = principal && run ? readPending(principal, run.run_id) : { pending: null, raw: null, blocked: false };
    localReceipt.current = null;
    setReceipt(null); setPending(stored.current.pending); setBlocked(stored.current.blocked);
    setBusy(false); setNotice('');
    setError(stored.current.blocked ? 'A saved export intent is unreadable. It has been preserved; a replacement cannot be sent until its storage is repaired.' : null);
    return () => { life.current.mounted = false; life.current.epoch++; };
  }, [principal, run?.run_id]);
  const current = useCallback((epoch: number, command: PendingDAGLogExport) => life.current.mounted
    && epoch === life.current.epoch && scope.current.principal === command.principal_id
    && scope.current.run?.run_id === command.run_id, []);
  const acknowledge = (next: DAGLogExportReceipt) => { localReceipt.current = next; setReceipt(next); };
  const transmit = useCallback(async (command: PendingDAGLogExport, raw: string | null) => {
    if (flight.current) return;
    const token = {}; flight.current = token;
    const epoch = life.current.epoch;
    setBusy(true); setError(null); setNotice('');
    try {
      const reply = await client.exportDAGLog(wire(command));
      if (!current(epoch, command)) return;
      if (reply.principal_id !== command.principal_id) throw new Error('The export reply did not match the retained principal.');
      acknowledge(reply);
      if (retire(command, raw)) {
        stored.current = { pending: null, raw: null, blocked: false }; setPending(null);
        setNotice(`Transition log exported for revision ${reply.run_revision}.`);
      } else setError('Export succeeded, but its saved intent could not be retired. The exact command remains retained.');
    } catch (cause) {
      if (!current(epoch, command)) return;
      if (definitive(cause) && retire(command, raw)) {
        stored.current = { pending: null, raw: null, blocked: false }; setPending(null);
      }
      setError(messageOf(cause));
    } finally {
      if (flight.current === token) { flight.current = null; if (current(epoch, command)) setBusy(false); }
    }
  }, [client, current]);
  const exportLog = useCallback(() => {
    const selected = scope.current;
    if (!selected.principal || !selected.run || flight.current || stored.current.blocked) return;
    let command = stored.current.pending;
    if (!command) {
      command = { principal_id: selected.principal, command_id: crypto.randomUUID(), run_id: selected.run.run_id, expected_run_revision: selected.run.revision };
      try {
        const key = keyFor(command.principal_id, command.run_id);
        if (localStorage.getItem(key) !== null) {
          stored.current.blocked = true; setBlocked(true);
          setError('Another saved export intent is present. Reopen this run to read it before retrying.'); return;
        }
        const raw = JSON.stringify(command);
        localStorage.setItem(key, raw);
        if (localStorage.getItem(key) !== raw) throw new Error('storage changed');
        stored.current = { pending: command, raw, blocked: false }; setPending(command);
      } catch { setError('The export intent could not be retained. No export was sent.'); return; }
    }
    void transmit(command, stored.current.raw);
  }, [transmit]);
  const copyPath = useCallback(async () => {
    const selected = scope.current;
    const saved = localReceipt.current ?? selected.run?.log_export;
    if (flight.current || !saved || saved.principal_id !== selected.principal || saved.run_id !== selected.run?.run_id) return;
    const command = { principal_id: selected.principal, command_id: saved.command_id, run_id: saved.run_id, expected_run_revision: saved.run_revision };
    const epoch = life.current.epoch; const token = {}; flight.current = token;
    setBusy(true); setError(null); setNotice('');
    try {
      const verified = await client.exportDAGLog(wire(command));
      if (!current(epoch, command)) return;
      if (!verified.replayed || verified.principal_id !== saved.principal_id || verified.receipt_id !== saved.receipt_id
        || verified.digest !== saved.digest || verified.path !== saved.path || verified.uri !== saved.uri || verified.size !== saved.size) {
        throw new Error('The replayed export receipt did not match the saved file.');
      }
      if (!navigator.clipboard?.writeText) throw new Error('Clipboard access is unavailable.');
      await navigator.clipboard.writeText(verified.path);
      if (!current(epoch, command)) return;
      acknowledge(verified); setNotice('Log path copied.');
    } catch (cause) {
      if (current(epoch, command)) setError(`Could not copy the log path. ${messageOf(cause)} The recorded path remains below for reference.`);
    } finally {
      if (flight.current === token) { flight.current = null; if (current(epoch, command)) setBusy(false); }
    }
  }, [client, current]);
  const hostReceipt = run?.log_export;
  const scopedHost = hostReceipt?.principal_id === principal && hostReceipt.run_id === run?.run_id ? hostReceipt : null;
  return { pending, receipt: receipt ?? scopedHost, busy, blocked, error, notice, exportLog, copyPath };
}
