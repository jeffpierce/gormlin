import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { createPushedReadController, ReadInvalidated, throwReadFailures, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import type { HostClient } from '../bridge/client';
import type { MCPServerItemPatch } from '../bridge/generated/config.gen';
import type { MCPCatalogView as MCPCatalogPage, MCPServerState } from '../bridge/mcpClient';
import { adminErrorText } from './adminErrorText';
import { errorCodeOf, reportConfigItemSave } from './configItemSaveEvent';
import { blankDraft, sameDraft, serverPatch, toDraft, type Draft } from './mcpServerDraft';
import { offersLine } from './mcpServerOffers';
import './MCPServersSettings.css';

const errorText = (cause: unknown) => adminErrorText(cause, 'MCP server operation failed.');
const STATE_WORDS: Readonly<Record<string, string>> = {
  connected: 'Connected', connecting: 'Connecting', stopped: 'Stopped', failed: 'Failed', auth_required: 'Needs authentication',
};
/** One worded status per server; generations and revisions stay in the mcp.client log. */
function statusLabel(state: MCPServerState | undefined): string {
  if (!state) return 'Not started';
  if (state.state === 'stopped' && !state.runtime_enabled) return 'Turned off';
  const label = STATE_WORDS[state.state] ?? state.state;
  return state.state === 'connected' ? `${label} · ${state.catalog_count} ${state.catalog_count === 1 ? 'tool' : 'tools'}` : label;
}
const without = <T,>(record: Record<string, T>, key: string): Record<string, T> => { const next = { ...record }; delete next[key]; return next; };

/**
 * Each server saves on its own (gormlin:189): Save sends that one server's add or edit, Remove sends that one
 * server's remove, and the list then re-reads what the host saved. There is no whole-list save, so a server
 * added or changed elsewhere meanwhile (the mcp tool, Microsoft 365 sign-in, gormlin.json) is never undone here.
 */
export function MCPServersSettings({ client, visible = true }: { readonly client: HostClient; readonly visible?: boolean }) {
  // saved: the host's list. edits: this editor's unsaved rows by draftKey (an edited saved row, or a new one).
  const [saved, setSaved] = useState<Draft[]>([]); const [edits, setEdits] = useState<Record<string, Draft>>({});
  const [runtime, setRuntime] = useState<readonly MCPServerState[]>([]); const [catalogs, setCatalogs] = useState<Record<string, MCPCatalogPage>>({});
  const [saving, setSaving] = useState<Record<string, boolean>>({}); const [confirmRemove, setConfirmRemove] = useState<string | null>(null);
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({}); const [refreshing, setRefreshing] = useState(false);
  const [serverBusy, setServerBusy] = useState<Record<string, boolean>>({}); const [serverErrors, setServerErrors] = useState<Record<string, { readonly kind: 'control' | 'catalog'; readonly message: string }>>({});
  const [readError, setReadError] = useState<string | null>(null);
  const [catalogErrors, setCatalogErrors] = useState<Record<string, string>>({});
  const [, setRuntimeError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const mounted = useRef(false); const serverSequence = useRef<Record<string, number>>({});
  const autoCatalogRefreshes = useRef(new Set<string>());
  const savedRef = useRef(saved); savedRef.current = saved;
  const editsRef = useRef(edits); editsRef.current = edits;
  const rows: Draft[] = [...saved.map((row) => edits[row.draftKey] ?? row), ...Object.values(edits).filter((row) => !saved.some((item) => item.draftKey === row.draftKey))];
  const rowsRef = useRef(rows); rowsRef.current = rows;
  // A saved server keeps its React row (and any open edit) across reads by name; a rename moves the key to the new name.
  const keyByName = useRef(new Map<string, string>());
  const owner = useRef<PushedReadController | null>(null);
  const shown = useRef(visible); shown.current = visible;
  const selectedPages = useRef<Record<string, number>>({});
  const refresh = () => owner.current ? owner.current.refresh() : Promise.reject(new ReadInvalidated());
  useLayoutEffect(() => {
    mounted.current = true;
    // 'config' moves the saved list; 'mcp.status' moves each server's runtime row (connecting -> connected/failed, tools, subscriptions).
    const controller = createPushedReadController(client, ['config', 'mcp.status'], async guard => {
      setRefreshing(previous => guard.isCurrent() ? true : previous);
      const failures: unknown[] = [];
      let revision: number | undefined;
      const observe = async (part: string, read: () => Promise<void>, required = () => true) => {
        try { guard.check(); await read(); }
        catch (cause) {
          if (guard.isCurrent() && !required()) return;
          failures.push(cause);
          console.warn('host.pane.reader_failed', { pane: 'admin', reader: 'admin.mcp-servers',
            epoch: guard.epoch, part, cause: guard.isCurrent() ? 'read-refused' : 'superseded' });
          if (part === 'config') setReadError(previous => guard.isCurrent() ? errorText(cause) : previous);
          else if (part === 'runtime') setRuntimeError(previous => guard.isCurrent() ? errorText(cause) : previous);
          else setCatalogErrors(previous => guard.isCurrent() && required() ? { ...previous, [part.slice(8)]: errorText(cause) } : previous);
        }
      };
      try {
        await observe('config', async () => {
          const view = await client.readConfig(); guard.check();
          revision = view.revision;
          const next = view.mcp_servers.map((server) => toDraft(server, keyByName.current.get(server.name) ?? crypto.randomUUID()));
          keyByName.current = new Map(next.map((row) => [row.name, row.draftKey]));
          savedRef.current = next;
          setSaved(previous => guard.isCurrent() ? next : previous);
          setReadError(previous => guard.isCurrent() ? null : previous);
        });
        await observe('runtime', async () => {
          const reply = await client.mcpStatus(); guard.check();
          setRuntime(previous => guard.isCurrent() ? reply.servers : previous);
          setRuntimeError(previous => guard.isCurrent() ? null : previous);
          for (const server of reply.servers) {
            if (!server.catalog_stale || autoCatalogRefreshes.current.has(server.name)) continue;
            autoCatalogRefreshes.current.add(server.name);
            try { await client.mcpCatalog({ server: server.name, offset: 0, refresh: true }); guard.check(); }
            catch (cause) {
              if (guard.isCurrent()) void client.uiEvent({ level: 'warn', event: 'mcp.catalog.open_refresh_failed', surface: 'admin',
                cause: errorText(cause), fields: { server: server.name } }).catch(() => undefined);
            }
          }
        });
        // Offset is an index into the current catalog, not a process cursor.
        // The UI replaces each page, so exactly one displayed page per server is required.
        for (const [name, offset] of Object.entries(selectedPages.current)) {
          if (!rowsRef.current.some(row => row.name === name)) continue;
          const required = () => rowsRef.current.some(row => row.name === name) && selectedPages.current[name] === offset;
          await observe(`catalog:${name}`, async () => {
            const page = await client.mcpCatalog({ server: name, offset }); guard.check();
            setCatalogErrors(previous => guard.isCurrent() && required() ? { ...previous, [name]: '' } : previous);
            setCatalogs(previous => guard.isCurrent() && required() ? { ...previous, [name]: page } : previous);
          }, required);
        }
        throwReadFailures(failures); guard.check();
        console.info('host.pane.reader_recovered', { pane: 'admin', reader: 'admin.mcp-servers',
          epoch: guard.epoch, pages: Object.keys(selectedPages.current).length, configRevision: revision });
      } finally {
        // Busy indicators describe the physical drain, so they settle even after hide/invalidation.
        setRefreshing(previous => owner.current === controller ? false : previous);
      }
    }, { initialRead: false, isCurrent: () => shown.current, minGapMs: 300 });
    owner.current = controller;
    setSaving({}); setServerBusy({});
    const onConfigChanged = () => { void controller.refresh().catch(() => undefined); };
    window.addEventListener('gormlin.config.changed', onConfigChanged);
    return () => {
      window.removeEventListener('gormlin.config.changed', onConfigChanged);
      controller.dispose(); mounted.current = false;
      if (owner.current === controller) owner.current = null;
    };
  }, [client]);
  useLayoutEffect(() => {
    if (!visible) { owner.current?.invalidate(); autoCatalogRefreshes.current.clear(); }
    else void owner.current?.refresh().catch(() => undefined);
  }, [visible, client]);
  const recover = useCallback(async (_epoch: number, context: RecoveryContext) => {
    if (!owner.current) throw new ReadInvalidated();
    await owner.current.refresh(context);
  }, []);
  const invalidate = useCallback(() => { owner.current?.invalidate(); }, []);
  usePaneRecoveryReader({ id: 'admin.mcp-servers', refresh: recover, invalidate, visible });
  const editRow = (key: string, change: (row: Draft) => Draft) => {
    setEdits((current) => {
      const base = savedRef.current.find((item) => item.draftKey === key); const row = current[key] ?? base; if (!row) return current;
      const next = change(row);
      return base && sameDraft(next, base) ? without(current, key) : { ...current, [key]: next };
    });
  };
  // One item patch, then the list re-reads the host's saved state. Every outcome is logged as admin.config_item.save.
  const applyItem = async (key: string, item: MCPServerItemPatch, submitted: Draft | undefined) => {
    const originalOwner = owner.current; const current = () => mounted.current && owner.current === originalOwner;
    const commandId = crypto.randomUUID(); const startedAt = performance.now();
    setSaving((now) => ({ ...now, [key]: true })); setRowErrors((now) => without(now, key)); setStatus(null);
    try {
      const receipt = await client.applyConfig({ command_id: commandId, patch: { mcp_server: item } });
      const applied = receipt.outcome === 'applied' && receipt.resulting_revision !== null;
      const outcome = applied && receipt.item?.already_removed ? 'already_removed' : applied ? 'applied' : 'rejected';
      reportConfigItemSave(client, { kind: 'mcp_server', op: item.op, itemId: item.name, outcome, startedAt, commandId,
        errorCode: receipt.error_code, cause: applied ? undefined : receipt.message || receipt.outcome,
        revisionBefore: receipt.observed_revision, revisionAfter: receipt.resulting_revision });
      if (!applied) { if (current()) setRowErrors((now) => ({ ...now, [key]: receipt.message || receipt.outcome })); return; }
      const name = item.server?.name ?? item.name;
      if (item.op === 'remove') keyByName.current.delete(item.name); else keyByName.current.set(name, key);
      const consumer = receipt.consumer_errors.length ? ` Consumer reported: ${receipt.consumer_errors.join(' · ')}` : '';
      const done = item.op === 'remove' ? (receipt.item?.already_removed ? 'was already removed' : 'removed') : 'saved';
      if (current()) setStatus(`MCP server "${name}" ${done}.${consumer}`);
      try { await originalOwner?.refresh(); } catch { /* The read owner shows its own failure; the applied save stands. */ }
      // Drop the saved edit unless it was changed again while saving.
      if (current()) setEdits((now) => item.op === 'remove' || now[key] === submitted ? without(now, key) : now);
    } catch (cause) {
      reportConfigItemSave(client, { kind: 'mcp_server', op: item.op, itemId: item.name, outcome: 'failed', startedAt, commandId,
        errorCode: errorCodeOf(cause), cause: errorText(cause) });
      if (current()) setRowErrors((now) => ({ ...now, [key]: errorText(cause) }));
    } finally { if (current()) setSaving((now) => without(now, key)); }
  };
  const saveRow = (row: Draft) => {
    const base = savedRef.current.find((item) => item.draftKey === row.draftKey);
    try {
      const server = serverPatch(row, base); // a malformed name=value line is refused here, before anything is sent
      void applyItem(row.draftKey, base ? { op: 'edit', name: base.name, server } : { op: 'add', name: row.name, server }, editsRef.current[row.draftKey]);
    } catch (cause) { setRowErrors((now) => ({ ...now, [row.draftKey]: errorText(cause) })); }
  };
  const removeRow = (row: Draft) => {
    setConfirmRemove(null);
    const base = savedRef.current.find((item) => item.draftKey === row.draftKey);
    if (!base) { setEdits((now) => without(now, row.draftKey)); return; } // never saved: nothing to tell the host
    void applyItem(row.draftKey, { op: 'remove', name: base.name }, undefined);
  };
  const beginServerOperation = (name: string) => {
    const sequence = (serverSequence.current[name] ?? 0) + 1; serverSequence.current[name] = sequence;
    setServerBusy((current) => ({ ...current, [name]: true }));
    setServerErrors((current) => without(current, name));
    return sequence;
  };
  const finishServerOperation = (name: string, sequence: number, originalOwner: PushedReadController | null) => {
    if (!mounted.current || owner.current !== originalOwner || serverSequence.current[name] !== sequence) return;
    setServerBusy((current) => owner.current === originalOwner && serverSequence.current[name] === sequence ? { ...current, [name]: false } : current);
  };
  const control = async (action: 'enable' | 'disable' | 'reconnect', name: string) => {
    const originalOwner = owner.current; const current = () => mounted.current && owner.current === originalOwner;
    const sequence = beginServerOperation(name); setStatus(null);
    try { const state = await client.mcpControl({ action, server_name: name }); if (current() && shown.current) setStatus(previous => current() && shown.current && serverSequence.current[name] === sequence ? `${name}: ${statusLabel(state)}` : previous); }
    catch (cause) { if (current() && serverSequence.current[name] === sequence) setServerErrors((currentState) => current() && shown.current && serverSequence.current[name] === sequence ? { ...currentState, [name]: { kind: 'control', message: errorText(cause) } } : currentState); }
    finally {
      try { if (current()) await originalOwner?.refresh(); } catch { /* Read owner displays failure. */ }
      finally { if (current()) finishServerOperation(name, sequence, originalOwner); }
    }
  };
  const loadCatalog = async (name: string, offset = 0, refreshCatalog = false) => {
    const originalOwner = owner.current; const current = () => mounted.current && owner.current === originalOwner;
    const selection = selectedPages.current[name]; const rowKey = rowsRef.current.find(row => row.name === name)?.draftKey;
    const sequence = beginServerOperation(name);
    try {
      // Only this explicit action may discover tools. It is never queued or replayed.
      if (refreshCatalog) await client.mcpCatalog({ server: name, offset, refresh: true });
      if (!current() || !shown.current || serverSequence.current[name] !== sequence || selectedPages.current[name] !== selection
        || !rowsRef.current.some(row => row.draftKey === rowKey && row.name === name)) return;
      selectedPages.current[name] = offset;
      await refresh();
    } catch (cause) {
      if (current() && serverSequence.current[name] === sequence)
        setServerErrors(previous => current() && serverSequence.current[name] === sequence
          ? { ...previous, [name]: { kind: 'catalog', message: errorText(cause) } } : previous);
    } finally { if (current()) finishServerOperation(name, sequence, originalOwner); }
  };
  return <section className="mcpServers" aria-labelledby="mcp-servers-heading">
    <header><h2 id="mcp-servers-heading">External MCP servers</h2><p title="Connections use host-managed MCP sessions. Host launches inherit the environment; configured sources name host variables. Each server saves on its own.">Connections use host-managed MCP sessions.</p></header>
    {readError && <p role="alert" className="mcpServers__error">Settings read failed: <CodedMessage text={readError} /></p>}
    <div className="mcpServers__list">{rows.map((row) => {
      const observed = runtime.find((item) => item.name === row.name); const catalog = catalogs[row.name];
      const savedRow = saved.find((item) => item.draftKey === row.draftKey);
      const edited = edits[row.draftKey] !== undefined;
      const runtimeBusy = serverBusy[row.name] ?? false;
      const rowLocked = saving[row.draftKey] ?? false;
      const runtimeLocked = refreshing || rowLocked || runtimeBusy || !row.name;
      const change = (patch: Partial<Draft>) => editRow(row.draftKey, (item) => ({ ...item, ...patch }));
      return <article className="mcpServers__row" key={row.draftKey}>
        <header><h3>{row.name || 'New MCP server'}</h3>{confirmRemove === row.draftKey
          ? <><button disabled={rowLocked} type="button" onClick={() => removeRow(row)}>Confirm remove</button><button disabled={rowLocked} type="button" onClick={() => setConfirmRemove(null)}>Keep server</button></>
          : <button disabled={rowLocked} type="button" onClick={() => savedRow ? setConfirmRemove(row.draftKey) : removeRow(row)}>Remove</button>}</header>
        <div className="mcpServers__fields">
          <label>Stable name<input disabled={rowLocked} value={row.name} onChange={(event) => change({ name: event.target.value })} /></label>
          <label>Transport<select disabled={rowLocked} value={row.transport} onChange={(event) => change({ transport: event.target.value as Draft['transport'] })}><option value="stdio">stdio</option><option value="streamable-http">streamable HTTP</option><option value="sse">legacy SSE</option></select></label>
          <label className="mcpServers__check"><input disabled={rowLocked} type="checkbox" checked={row.enabled} onChange={(event) => change({ enabled: event.target.checked })} />Saved configuration enabled</label>
          {row.transport === 'stdio' ? <>
            <label>Command<input disabled={rowLocked} value={row.command ?? ''} onChange={(event) => change({ command: event.target.value })} /></label>
            <label>Working directory<input disabled={rowLocked} value={row.working_directory ?? ''} onChange={(event) => change({ working_directory: event.target.value })} /></label>
            <label>Launch mode<select disabled={rowLocked} value={row.sandbox?.mode ?? 'os'} onChange={(event) => change({ sandbox: event.target.value === 'container' ? { mode: 'container', image: row.sandbox?.image ?? '' } : { mode: 'os' } })}><option value="os">Host (unrestricted)</option><option value="container">Container</option></select></label>
            {row.sandbox?.mode === 'container' && <label>Container image<input disabled={rowLocked} value={row.sandbox.image ?? ''} onChange={(event) => change({ sandbox: { mode: 'container', image: event.target.value } })} placeholder="node:22-alpine" /></label>}
            <p className="mcpServers__help" title={row.sandbox?.mode === 'container' ? 'Runs in the image you name (pull it first) with the working directory mounted.' : 'Runs with your account’s privileges and inherits Gormlin’s host environment, including credentials. Gormlin’s data folder and credential stores are accessible.'}>{row.sandbox?.mode === 'container' ? 'Runs in your named image, with the folder mounted.' : 'Unrestricted host access, including Gormlin data and inherited credentials.'}</p>
            <label className="mcpServers__wide">Arguments, one argv entry per line<textarea disabled={rowLocked} rows={3} value={row.argumentsText} onChange={(event) => change({ argumentsText: event.target.value })} /></label>
            <label className="mcpServers__wide">Environment source, target variable=host variable<textarea disabled={rowLocked} rows={3} value={row.environmentFromText} onChange={(event) => change({ environmentFromText: event.target.value })} placeholder="NODE_ENV=NODE_ENV" /></label>
            <p className="mcpServers__help">Literal environment keys preserved: {(row.environment_keys ?? []).length ? (row.environment_keys ?? []).join(', ') : 'none'}. Values are never returned to this editor.</p>
          </> : <>
            <label className="mcpServers__wide">HTTP URL<input disabled={rowLocked} value={row.url ?? ''} onChange={(event) => change({ url: event.target.value, urlEdited: true })} />{row.url_redacted && <span className="mcpServers__help" title="Credentials, query, and fragment are hidden. The saved URL stays unchanged until you edit this field.">Hidden parts stay saved until you edit this field.</span>}</label>
            <label className="mcpServers__wide">Header source, header name=host variable<textarea disabled={rowLocked} rows={3} value={row.headersText} onChange={(event) => change({ headersText: event.target.value })} placeholder="Authorization=REMOTE_AUTH" /></label>
            <label>Bearer token host variable<input disabled={rowLocked} value={row.bearer_token_environment ?? ''} onChange={(event) => change({ bearer_token_environment: event.target.value })} /></label>
          </>}
        </div>
        <div className="mcpServers__actions"><span>{!savedRow ? 'Not saved yet' : edited ? 'Unsaved changes' : 'Saved'}</span>{edited && savedRow && <button disabled={rowLocked} type="button" onClick={() => setEdits((now) => without(now, row.draftKey))}>Discard</button>}<button className="mcpServers__primary" disabled={rowLocked || !edited || !row.name} type="button" onClick={() => saveRow(row)}>{rowLocked ? 'Saving…' : 'Save server'}</button></div>
        {rowErrors[row.draftKey] && <p role="alert" className="mcpServers__error"><CodedMessage text={rowErrors[row.draftKey]} /></p>}
        <div className="mcpServers__runtime"><strong>{statusLabel(observed)}</strong>{offersLine(observed) && <span>{offersLine(observed)}</span>}{observed?.cause && <span className="mcpServers__error">{observed.cause}</span>}{observed?.stderr_tail && <pre className="mcpServers__help">Server stderr (redacted, last 4 KB): {observed.stderr_tail}</pre>}{catalogErrors[row.name] && <span role="alert" className="mcpServers__error">Catalog read failed: {catalogErrors[row.name]}</span>}{serverErrors[row.name] && <span role="alert" className="mcpServers__error">This server operation failed: {serverErrors[row.name].message}</span>}</div>
        <div className="mcpServers__actions"><button disabled={runtimeLocked} type="button" onClick={() => void control('enable', row.name)}>Enable</button><button disabled={runtimeLocked} type="button" onClick={() => void control('disable', row.name)}>Disable</button><button disabled={runtimeLocked} type="button" onClick={() => void control('reconnect', row.name)}>Reconnect</button><button disabled={runtimeLocked} type="button" onClick={() => void loadCatalog(row.name, 0, true)}>Refresh catalog</button></div>
        {catalog && <div className="mcpServers__catalog"><p>{catalog.returned_count === catalog.tool_count ? `${catalog.tool_count} ${catalog.tool_count === 1 ? 'tool' : 'tools'}` : `Tools ${catalog.returned_count === 0 ? 0 : catalog.offset + 1}–${catalog.offset + catalog.returned_count} of ${catalog.tool_count}`}</p>{(observed?.catalog_stale || serverErrors[row.name]?.kind === 'catalog') && <p className="mcpServers__help">Showing the cached last-known catalog; latest catalog status: {serverErrors[row.name]?.kind === 'catalog' ? serverErrors[row.name].message : observed?.cause ?? 'stale'}.</p>}<ul>{catalog.tools.map((tool, index) => <li key={`${String(tool.name ?? index)}-${index}`}><strong>{typeof tool.name === 'string' ? tool.name : 'Unnamed tool'}</strong>{typeof tool.description === 'string' && <> <span>{tool.description}</span></>}</li>)}</ul>{catalog.next_offset !== null && <button disabled={runtimeLocked} type="button" onClick={() => void loadCatalog(row.name, catalog.next_offset ?? 0)}>More tools</button>}</div>}
      </article>;
    })}</div>
    <div className="mcpServers__actions"><button type="button" onClick={() => { const row = blankDraft(); setEdits((now) => ({ ...now, [row.draftKey]: row })); }}>Add server</button><button disabled={refreshing} type="button" onClick={() => void refresh().catch(() => undefined)}>{refreshing ? 'Refreshing…' : 'Refresh'}</button></div>
    {status && <p role="status">{status}</p>}
  </section>;
}
