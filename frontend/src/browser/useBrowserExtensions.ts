import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { pageHostClient } from '../bridge/client';
import { SchemaBrowserExtensions as BROWSER_EXTENSIONS, extensionsFromEvent, extensionsReplyOf, type BrowserExtension, type BrowserExtensionsAction, type ExtensionsReply } from './browserExtensionsClient';
import type { BrowserExtensionsCommand } from '../bridge/generated/browserExtensions.gen';

const REPLY_MS = 20_000;
// Native confirmation and folder dialogs allow ten minutes for an answer.
const DIALOG_MS = 10 * 60_000 + 15_000;
const MAX_PENDING = 8;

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
  readonly openPopup: (id: string) => void;
  readonly dismissError: () => void;
}

const uuid = (): string => typeof globalThis.crypto?.randomUUID === 'function' ? globalThis.crypto.randomUUID() : `ext-${Date.now()}-${Math.random().toString(16).slice(2)}`;
const messageOf = (cause: unknown): string => cause instanceof Error ? cause.message : 'The extension request failed.';

/** Owns the panel's view of the host's extension list: one list request on mount, then the host's pushes. */
export function useBrowserExtensions(): BrowserExtensionsApi {
  const client = useMemo(() => pageHostClient(), []);
  const waiting = useRef(0);
  const mounted = useRef(true);
  const pushes = useRef(0);
  const [extensions, setExtensions] = useState<readonly BrowserExtension[] | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => client.subscribeEvents((event) => {
    if (event.schema_version !== BROWSER_EXTENSIONS) return;
    if (!mounted.current) return;
    try { setExtensions(extensionsFromEvent(event.payload)); pushes.current += 1; } catch (cause) { setError(messageOf(cause)); }
  }), [client]);

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);

  const send = useCallback(async (command: BrowserExtensionsCommand): Promise<ExtensionsReply> => {
    if (waiting.current >= MAX_PENDING) throw new Error('Too many extension requests are waiting on the host.');
    waiting.current += 1;
    try {
      const payload = await client.request('command', BROWSER_EXTENSIONS, { ...command }, [BROWSER_EXTENSIONS], command.action === 'pick_folder' || command.action === 'remove' ? DIALOG_MS : REPLY_MS);
      return extensionsReplyOf(payload, command.action);
    } catch (cause) {
      if (cause instanceof Error) throw cause;
      const text = typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : '';
      throw new Error(text || 'The host did not answer the extension request.');
    } finally { waiting.current -= 1; }
  }, [client]);

  const run = useCallback(async (key: string, work: () => Promise<void>): Promise<void> => {
    setBusy(key); setError('');
    try { await work(); } catch (cause) { if (mounted.current) setError(messageOf(cause)); } finally { if (mounted.current) setBusy(null); }
  }, []);

  const readList = useCallback(async (): Promise<void> => {
    const seen = pushes.current;
    const reply = await send({ action: 'list' });
    // A push that arrived while this request was in flight is newer than this reply.
    if (mounted.current && pushes.current === seen && reply.extensions !== undefined) setExtensions(reply.extensions);
  }, [send]);

  const refresh = useCallback((): void => { void run('list', readList); }, [run, readList]);

  const addFromFolder = useCallback((): void => {
    void run('install', async () => {
      const picked = await send({ action: 'pick_folder' });
      if (picked.cancelled === true || picked.folder === undefined || picked.folder === '') return;
      await send({ action: 'install', folder: picked.folder });
    });
  }, [run, send]);
  const setEnabled = useCallback((id: string, enabled: boolean): void => { void run(id, async () => { await send({ action: 'set_enabled', id, enabled }); }); }, [run, send]);
  const remove = useCallback((id: string): void => {
    void run(id, async () => {
      const failure = await send({ action: 'remove', id }).then(() => undefined, messageOf);
      try {
        await readList();
      } catch (cause) {
        if (failure !== undefined) throw new Error(`${failure} Could not refresh extensions: ${messageOf(cause)}`);
        throw cause;
      }
      if (failure !== undefined) throw new Error(failure);
    });
  }, [run, send, readList]);
  const openOptions = useCallback((id: string): void => { void run(id, async () => { await send({ action: 'open_options', id }); }); }, [run, send]);
  const openPopup = useCallback((id: string): void => { void run(id, async () => { await send({ action: 'open_popup', id }); }); }, [run, send]);
  const dismissError = useCallback((): void => setError(''), []);
  return { extensions, error, busy, refresh, addFromFolder, setEnabled, remove, openOptions, openPopup, dismissError };
}
