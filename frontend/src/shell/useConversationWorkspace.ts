import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationWorkspace, WorkspaceCommand, WorkspaceScope } from '../bridge/conversationWorkspaceRequests';
import type { WorkspaceSnapshot } from '../bridge/onboardingWorkspaceRequests';
import { typedErrorOf } from './transcriptModel';

interface Intent { scope: WorkspaceScope; revision: number; picker?: string; command?: WorkspaceCommand }
const storageKey = (principal: string, conversation: string) => `gormlin.conversation.workspace.v1:${principal}:${conversation}`;
const text = (reason: unknown) => reason instanceof Error ? reason.message : typedErrorOf(reason)?.message ?? 'The repository request is unconfirmed.';
function load(key: string, conversation: string): Intent | null {
  const raw = localStorage.getItem(key);
  if (!raw) return null;
  if (raw.length > 131072) throw new Error('The saved repository request exceeds its bound.');
  const x = JSON.parse(raw) as Intent;
  if (!x || x.scope?.conversation_id !== conversation || typeof x.scope.attachment_id !== 'string' || !x.scope.attachment_id
    || !Number.isSafeInteger(x.scope.expected_attachment_revision) || x.scope.expected_attachment_revision < 1
    || !Number.isSafeInteger(x.revision) || x.revision < 0 || (!x.picker && !x.command)
    || (x.picker && (typeof x.picker !== 'string' || x.picker.length > 128))
    || (x.command && (typeof x.command.command_id !== 'string' || !x.command.command_id || x.command.conversation_id !== conversation
      || x.command.attachment_id !== x.scope.attachment_id || x.command.expected_attachment_revision !== x.scope.expected_attachment_revision
      || x.command.expected_workspace_revision !== x.revision || typeof x.command.path !== 'string' || x.command.path.length > 32768))) {
    throw new Error('The saved repository request could not be read. It has not been replaced.');
  }
  return x;
}

/** One mounted controller owns one exact conversation; stored requests never follow the active tab. */
export function useConversationWorkspace(client: HostClient, principal: string, scope: WorkspaceScope) {
  const key = storageKey(principal, scope.conversation_id);
  const [selection, setSelection] = useState<ConversationWorkspace | null>(null);
  const [defaults, setDefaults] = useState<WorkspaceSnapshot | null>(null);
  const [picker, setPicker] = useState<WorkspaceSnapshot | null>(null);
  const [intent, setIntent] = useState<Intent | null>(null);
  const [busy, setBusy] = useState(false), [error, setError] = useState<string | null>(null);
  const [loaded, setLoaded] = useState(false), [settled, setSettled] = useState(false), [saved, setSaved] = useState(false);
  const alive = useRef(true), working = useRef(false), retained = useRef<Intent | null>(null);
  useEffect(() => {
    alive.current = true;
    try { const x = load(key, scope.conversation_id); retained.current = x; setIntent(x); setLoaded(true); }
    catch (reason) { setError(text(reason)); }
    return () => { alive.current = false; };
  }, [key, scope.conversation_id]);
  const remember = (x: Intent) => { localStorage.setItem(key, JSON.stringify(x)); retained.current = x; setIntent(x); };
  const clear = () => { localStorage.removeItem(key); retained.current = null; setIntent(null); setPicker(null); };
  const observe = useCallback(async () => {
    const [next, defaultState] = await Promise.all([client.readConversationWorkspace(scope), client.readWorkspace(retained.current?.picker)]);
    if (!alive.current) return null;
    setSelection(next); setDefaults(defaultState); setPicker(defaultState); setError(null);
    return { next, defaultState };
  }, [client, scope]);
  const apply = async (x: Intent) => {
    if (!x.command) return;
    const receipt = await client.setConversationWorkspace(x.command);
    if (!alive.current) return;
    setSettled(true);
    const observed = await observe();
    if (!observed) return;
    if (observed.next.revision < receipt.workspace.revision || observed.next.path !== receipt.workspace.path) {
      throw new Error('The saved repository has changed since this request. The current selection is shown.');
    }
    clear(); setSaved(true);
  };
  const run = async (action: () => Promise<unknown>) => {
    if (!loaded || working.current) return;
    working.current = true; setBusy(true); setError(null);
    try { await action(); }
    catch (reason) {
      if (alive.current) {
        setError(text(reason));
        const code = typedErrorOf(reason)?.code;
        if (code && ['ERR-CATALOG-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONFIG-INVALID', 'ERR-CONVERSATION-MISSING', 'ERR-PROTOCOL-UNQUALIFIED'].includes(code)) setSettled(true);
      }
    } finally { if (alive.current) { working.current = false; setBusy(false); } }
  };
  const read = async () => run(async () => {
    const observed = await observe(), x = retained.current;
    if (!observed || !x || x.command || observed.defaultState.selection?.status !== 'selected') return;
    const command: WorkspaceCommand = { ...x.scope, command_id: crypto.randomUUID(), expected_workspace_revision: x.revision, path: observed.defaultState.selection.path! };
    const next = { ...x, command }; remember(next); await apply(next);
  });
  // Loading a retained command observes first. Replaying it always needs the explicit Retry action.
  useEffect(() => { if (loaded) void read(); }, [loaded, observe]);
  const choosing = picker?.selection?.status === 'choosing';
  const readRef = useRef(read); readRef.current = read;
  useEffect(() => {
    if (!choosing) return;
    const timer = window.setInterval(() => void readRef.current(), 1000);
    return () => window.clearInterval(timer);
  }, [choosing]);
  useEffect(() => {
    if (!busy && picker?.selection?.status === 'selected' && intent && !intent.command) void readRef.current();
  }, [busy, picker?.selection?.status, intent]);
  const choose = () => run(async () => {
    if (retained.current || !selection) return;
    const x: Intent = { scope, revision: selection.revision, picker: crypto.randomUUID() };
    remember(x); setSettled(false); setSaved(false);
    const next = await client.chooseRepository(x.picker!);
    if (alive.current) setPicker(next);
  });
  const useDefault = () => run(async () => {
    if (retained.current || !selection) return;
    const x: Intent = { scope, revision: selection.revision,
      command: { ...scope, command_id: crypto.randomUUID(), expected_workspace_revision: selection.revision, path: '' } };
    remember(x); setSettled(false); setSaved(false); await apply(x);
  });
  const retry = () => run(async () => {
    const x = retained.current; if (!x) return;
    if (x.command) await apply(x);
    else if (x.picker) { const next = await client.chooseRepository(x.picker); if (alive.current) setPicker(next); }
  });
  const cancel = () => run(async () => {
    const id = retained.current?.picker; if (!id) return;
    const next = await client.cancelRepositoryChoice(id); if (alive.current) setPicker(next);
  });
  const canForget = Boolean(intent && (settled || (!intent.command && (picker?.selection_error === 'selection_not_found'
    || picker?.selection?.status === 'cancelled' || picker?.selection?.status === 'failed'))));
  const forget = () => run(async () => {
    if (!canForget || !(await observe())) return;
    clear(); setSettled(false); setSaved(false);
  });
  return { selection, defaults, picker, intent, busy, loaded, choosing, error, settled, saved, canForget, read, choose, useDefault, retry, cancel, forget };
}
