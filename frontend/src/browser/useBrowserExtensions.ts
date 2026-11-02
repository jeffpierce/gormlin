import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createTransport } from '../bridge/transport';
import { Schema } from '../bridge/schemas';
import { SchemaBrowserExtensions as BROWSER_EXTENSIONS, extensionsFromEvent, extensionsReplyOf, type BrowserExtension, type BrowserExtensionsAction, type ExtensionsReply } from './browserExtensionsClient';
import type { BrowserExtensionsCommand } from '../bridge/generated/browserExtensions.gen';

const REPLY_MS = 20_000;
// The host bounds the folder chooser at ten minutes; the page waits slightly longer so the host's answer wins.
const PICK_MS = 10 * 60_000 + 15_000;
const MAX_PENDING = 8;

interface Pending { readonly action: BrowserExtensionsAction; readonly resolve: (reply: ExtensionsReply) => void; readonly reject: (error: Error) => void; readonly timer: ReturnType<typeof setTimeout> }

export interface BrowserExtensionsApi {
  /** null until the first list arrives. */
  readonly extensions: readonly BrowserExtension[] | null;
  /** The host's or Chrome's text for the last failure; cleared by the next operation or dismissError. */
  readonly error: string;
  /** What is in flight: 'list', 'install', or an extension id. */
  readonly busy: string | null;
  readonly refresh: () => void;
  readonly addFromFolder: () => void;
  readonly setEnabled: (id: string, enabled: boolean) => void;
  readonly remove: (id: string) => void;
  readonly openOptions: (id: string) => void;
  readonly dismissError: () => void;
}

const uuid = (): string => typeof globalThis.crypto?.randomUUID === 'function' ? globalThis.crypto.randomUUID() : `ext-${Date.now()}-${Math.random().toString(16).slice(2)}`;
const messageOf = (cause: unknown): string => cause instanceof Error ? cause.message : 'The extension request failed.';

/** Owns the panel's view of the host's extension list: one list request on mount, then the host's pushes. */
export function useBrowserExtensions(): BrowserExtensionsApi {
  const transport = useMemo(() => createTransport(), []);
  const pending = useRef(new Map<string, Pending>());
  const pushes = useRef(0);
  const [extensions, setExtensions] = useState<readonly BrowserExtension[] | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => transport.subscribe((env) => {
    if (env.schema_version === BROWSER_EXTENSIONS && env.kind === 'event') {
      try { setExtensions(extensionsFromEvent(env.payload)); pushes.current += 1; } catch (cause) { setError(messageOf(cause)); }
      return;
    }
    const waiting = env.kind === 'reply' ? pending.current.get(env.correlation_id) : undefined;
    if (waiting === undefined) return;
    pending.current.delete(env.correlation_id);
    clearTimeout(waiting.timer);
    if (env.schema_version === Schema.BridgeError) {
      const payload = env.payload as Record<string, unknown> | null;
      waiting.reject(new Error(typeof payload?.message === 'string' ? payload.message : 'The extension request was refused.'));
    } else if (env.schema_version === BROWSER_EXTENSIONS) {
      try { waiting.resolve(extensionsReplyOf(env.payload, waiting.action)); } catch (cause) { waiting.reject(cause instanceof Error ? cause : new Error(messageOf(cause))); }
    } else {
      waiting.reject(new Error('The host answered the extension request with an unexpected message.'));
    }
  }), [transport]);

  useEffect(() => () => {
    pending.current.forEach((waiting) => { clearTimeout(waiting.timer); waiting.reject(new Error('The Browser surface closed.')); });
    pending.current.clear();
  }, []);

  const send = useCallback((command: BrowserExtensionsCommand): Promise<ExtensionsReply> => new Promise((resolve, reject) => {
    if (pending.current.size >= MAX_PENDING) { reject(new Error('Too many extension requests are waiting on the host.')); return; }
    const correlation_id = uuid();
    const timer = setTimeout(() => {
      pending.current.delete(correlation_id);
      reject(new Error('The host did not answer the extension request.'));
    }, command.action === 'pick_folder' ? PICK_MS : REPLY_MS);
    pending.current.set(correlation_id, { action: command.action, resolve, reject, timer });
    const sent = transport.send({ kind: 'command', schema_version: BROWSER_EXTENSIONS, correlation_id, payload: { ...command } });
    if (!sent.ok) { pending.current.delete(correlation_id); clearTimeout(timer); reject(new Error('The native host is unavailable.')); }
  }), [transport]);

  const run = useCallback(async (key: string, work: () => Promise<void>): Promise<void> => {
    setBusy(key); setError('');
    try { await work(); } catch (cause) { setError(messageOf(cause)); } finally { setBusy(null); }
  }, []);

  const refresh = useCallback((): void => {
    const seen = pushes.current;
    void run('list', async () => {
      const reply = await send({ action: 'list' });
      // A push that arrived while this request was in flight is newer than this reply.
      if (pushes.current === seen && reply.extensions !== undefined) setExtensions(reply.extensions);
    });
  }, [run, send]);

  const addFromFolder = useCallback((): void => {
    void run('install', async () => {
      const picked = await send({ action: 'pick_folder' });
      if (picked.cancelled === true || picked.folder === undefined || picked.folder === '') return;
      await send({ action: 'install', folder: picked.folder });
    });
  }, [run, send]);
  const setEnabled = useCallback((id: string, enabled: boolean): void => { void run(id, async () => { await send({ action: 'set_enabled', id, enabled }); }); }, [run, send]);
  const remove = useCallback((id: string): void => { void run(id, async () => { await send({ action: 'remove', id }); }); }, [run, send]);
  const openOptions = useCallback((id: string): void => { void run(id, async () => { await send({ action: 'open_options', id }); }); }, [run, send]);
  const dismissError = useCallback((): void => setError(''), []);
  return { extensions, error, busy, refresh, addFromFolder, setEnabled, remove, openOptions, dismissError };
}
