import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { createPushedReadController, ReadInvalidated, throwReadFailures, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import type { HostClient } from '../bridge/client';
import type { MCPServerPatch, MCPServerView } from '../bridge/configClient';
import type { MCPCatalogView as MCPCatalogPage, MCPServerState } from '../bridge/mcpClient';
import { adminErrorText } from './adminErrorText';
import { rebaseDraft } from './mcpDraftRebase';
import { offersLine } from './mcpServerOffers';
import './MCPServersSettings.css';

interface Draft extends Omit<MCPServerView, 'arguments' | 'environment_from' | 'header_environment'> {
  readonly draftKey: string; readonly argumentsText: string; readonly environmentFromText: string; readonly headersText: string; readonly urlEdited: boolean;
}
const toDraft = (servers: readonly MCPServerView[]): Draft[] => servers.map((server) => ({
  ...server, draftKey: crypto.randomUUID(), argumentsText: (server.arguments ?? []).join('\n'),
  environmentFromText: Object.entries(server.environment_from ?? {}).map(([key, value]) => `${key}=${value}`).join('\n'),
  headersText: Object.entries(server.header_environment ?? {}).map(([key, value]) => `${key}=${value}`).join('\n'), urlEdited: false,
}));
// These fields are not editable here: retain their latest saved values even
// when this row has unrelated unsaved edits or is renamed.
function rebaseServers(base: readonly Draft[], draft: readonly Draft[], next: readonly Draft[]): Draft[] {
  return rebaseDraft(base, draft, next).map((row) => {
    const current = next.find((item) => item.draftKey === row.draftKey);
    return current ? { ...row, hidden_tools: current.hidden_tools, read_only: current.read_only } : row;
  });
}
const clone = (rows: readonly Draft[]) => rows.map((row) => ({ ...row }));
function pairs(raw: string, label: string): Record<string, string> {
  const out: Record<string, string> = Object.create(null) as Record<string, string>;
  if (!raw) return out;
  for (const line of raw.split(/\r?\n/)) {
    const split = line.indexOf('='); const key = split < 0 ? '' : line.slice(0, split); const value = split < 0 ? '' : line.slice(split + 1);
    if (!key || key.trim() !== key || !value || value.trim() !== value) throw new Error(`${label} entries must be exact name=value pairs, one per line.`);
    if (Object.prototype.hasOwnProperty.call(out, key)) throw new Error(`${label} names ${JSON.stringify(key)} twice.`);
    out[key] = value;
  }
  return out;
}
function configsForSave(rows: readonly Draft[]): MCPServerPatch[] {
  if (rows.length > 64) throw new Error('At most 64 MCP servers are allowed.');
  return rows.map((row) => {
    const common = { name: row.name, enabled: row.enabled, transport: row.transport,
      read_only: row.read_only, ...(row.hidden_tools !== undefined ? { hidden_tools: [...row.hidden_tools] } : {}) };
    if (row.transport === 'stdio') return { ...common, command: row.command ?? '', arguments: row.argumentsText === '' ? [] : row.argumentsText.split(/\r?\n/),
      ...(row.working_directory ? { working_directory: row.working_directory } : {}), environment_from: pairs(row.environmentFromText, 'Environment sources'),
      ...(row.sandbox ? { sandbox: row.sandbox.mode === 'container' ? { mode: 'container', image: row.sandbox.image ?? '' } : { mode: 'os' } } : {}) };
    return { ...common, url: row.url ?? '', header_environment: pairs(row.headersText, 'Header sources'),
      ...(row.bearer_token_environment ? { bearer_token_environment: row.bearer_token_environment } : {}),
      ...(row.url_redacted && !row.urlEdited ? { preserve_url: true } : {}) };
  });
}
const blank = (): Draft => ({ draftKey: crypto.randomUUID(), name: '', enabled: false, transport: 'stdio', command: '', argumentsText: '',
  working_directory: '', url: '', environmentFromText: '', headersText: '', bearer_token_environment: '', environment_keys: [], url_redacted: false, urlEdited: false });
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

export function MCPServersSettings({ client, visible = true }: { readonly client: HostClient; readonly visible?: boolean }) {
  const [saved, setSaved] = useState<Draft[]>([]); const [draft, setDraft] = useState<Draft[]>([]);
  const [runtime, setRuntime] = useState<readonly MCPServerState[]>([]); const [catalogs, setCatalogs] = useState<Record<string, MCPCatalogPage>>({});
  const [busy, setBusy] = useState(false); const [refreshing, setRefreshing] = useState(false); const [runtimeRefreshing, setRuntimeRefreshing] = useState(false);
  const [serverBusy, setServerBusy] = useState<Record<string, boolean>>({}); const [serverErrors, setServerErrors] = useState<Record<string, { readonly kind: 'control' | 'catalog'; readonly message: string }>>({});
  const [readError, setReadError] = useState<string | null>(null);
  const [catalogErrors, setCatalogErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null); const [, setRuntimeError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const mounted = useRef(false); const serverSequence = useRef<Record<string, number>>({});
  const dirty = JSON.stringify(saved) !== JSON.stringify(draft);
  const hasDraft = useRef(dirty); hasDraft.current = dirty;
  const draftRef = useRef(draft); draftRef.current = draft;
  const base = useRef<Draft[]>([]); const baseRevision = useRef<number>();
  const owner = useRef<PushedReadController | null>(null);
  const shown = useRef(visible); shown.current = visible;
  const selectedPages = useRef<Record<string, number>>({});
  const editGeneration = useRef(0); const commandGeneration = useRef(0);
  const editDraft = (change: (rows: Draft[]) => Draft[]) => {
    editGeneration.current++; const next = change(draftRef.current);
    draftRef.current = next; hasDraft.current = true; setDraft(next);
  };
  const resetDraft = useRef<{ edit: number; command: number; owner: PushedReadController } | null>(null);
  const readConfig = async (preserveDraft: boolean) => {
    if (!preserveDraft && owner.current) resetDraft.current = { edit: editGeneration.current, command: commandGeneration.current, owner: owner.current };
    if (!owner.current) throw new ReadInvalidated();
    await owner.current.refresh();
  };
  const refreshRuntime = () => readConfig(true);
  useLayoutEffect(() => {
    mounted.current = true;
    // 'config' moves the saved list; 'mcp.status' moves each server's runtime row (connecting -> connected/failed, tools, subscriptions).
    const controller = createPushedReadController(client, ['config', 'mcp.status'], async guard => {
      setRefreshing(previous => guard.isCurrent() ? true : previous);
      setRuntimeRefreshing(previous => guard.isCurrent() ? true : previous);
      const requestedReset = resetDraft.current;
      const failures: unknown[] = [];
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
          const rows = toDraft(view.mcp_servers).map(row => ({ ...row,
            draftKey: base.current.find(old => old.name === row.name)?.draftKey ?? row.draftKey }));
          const edit = editGeneration.current;
          const reset = requestedReset?.owner === controller && requestedReset.edit === edit && requestedReset.command === commandGeneration.current;
          const priorBase = base.current;
          const preserve = !reset && hasDraft.current;
          const next = !reset && hasDraft.current ? rebaseServers(base.current, draftRef.current, rows) : clone(rows);
          // Observation refreshes never move an edited row's original comparison base.
          if (!preserve) { base.current = rows; baseRevision.current = view.revision; }
          else {
            // Advance only untouched rows. Edited/deleted rows keep their original base.
            base.current = priorBase.map(old => {
              const edited = draftRef.current.find(row => row.draftKey === old.draftKey);
              return JSON.stringify(edited) === JSON.stringify(old)
                ? rows.find(row => row.draftKey === old.draftKey) ?? old : old;
            });
            base.current.push(...rows.filter(row => !priorBase.some(old => old.draftKey === row.draftKey)));
          }
          if (resetDraft.current === requestedReset) resetDraft.current = null;
          draftRef.current = next;
          setSaved(previous => guard.isCurrent() ? rows : previous);
          setDraft(previous => guard.isCurrent() && editGeneration.current === edit ? next : previous);
          setReadError(previous => guard.isCurrent() ? null : previous);
        });
        await observe('runtime', async () => {
          const reply = await client.mcpStatus(); guard.check();
          setRuntime(previous => guard.isCurrent() ? reply.servers : previous);
          setRuntimeError(previous => guard.isCurrent() ? null : previous);
        });
        // Offset is an index into the current catalog, not a process cursor.
        // The UI replaces each page, so exactly one displayed page per server is required.
        for (const [name, offset] of Object.entries(selectedPages.current)) {
          if (!draftRef.current.some(row => row.name === name)) continue;
          const required = () => draftRef.current.some(row => row.name === name) && selectedPages.current[name] === offset;
          await observe(`catalog:${name}`, async () => {
            const page = await client.mcpCatalog({ server: name, offset }); guard.check();
            setCatalogErrors(previous => guard.isCurrent() && required() ? { ...previous, [name]: '' } : previous);
            setCatalogs(previous => guard.isCurrent() && draftRef.current.some(row => row.name === name) && selectedPages.current[name] === offset
              ? { ...previous, [name]: page } : previous);
          }, required);
        }
        throwReadFailures(failures); guard.check();
        console.info('host.pane.reader_recovered', { pane: 'admin', reader: 'admin.mcp-servers',
          epoch: guard.epoch, pages: Object.keys(selectedPages.current).length, baseRevision: baseRevision.current });
      } finally {
        // Busy indicators describe the physical drain, so they settle even after hide/invalidation.
        setRefreshing(previous => owner.current === controller ? false : previous);
        setRuntimeRefreshing(previous => owner.current === controller ? false : previous);
      }
    }, { initialRead: false, isCurrent: () => shown.current, minGapMs: 300 });
    owner.current = controller; resetDraft.current = null;
    setBusy(false); setServerBusy({});
    const onConfigChanged = () => { void controller.refresh().catch(() => undefined); };
    window.addEventListener('gormlin.config.changed', onConfigChanged);
    return () => {
      window.removeEventListener('gormlin.config.changed', onConfigChanged);
      controller.dispose(); mounted.current = false;
      if (owner.current === controller) owner.current = null;
    };
  }, [client]);
  useLayoutEffect(() => {
    if (!visible) owner.current?.invalidate();
    else void owner.current?.refresh().catch(() => undefined);
  }, [visible, client]);
  const recover = useCallback(async (_epoch: number, context: RecoveryContext) => {
    if (!owner.current) throw new ReadInvalidated();
    await owner.current.refresh(context);
  }, []);
  const invalidate = useCallback(() => { owner.current?.invalidate(); }, []);
  usePaneRecoveryReader({ id: 'admin.mcp-servers', refresh: recover, invalidate, visible });
  const beginServerOperation = (name: string) => {
    const sequence = (serverSequence.current[name] ?? 0) + 1; serverSequence.current[name] = sequence;
    setServerBusy((current) => ({ ...current, [name]: true }));
    setServerErrors((current) => { const next = { ...current }; delete next[name]; return next; });
    return sequence;
  };
  const finishServerOperation = (name: string, sequence: number, originalOwner: PushedReadController | null) => {
    if (!mounted.current || owner.current !== originalOwner || serverSequence.current[name] !== sequence) return;
    setServerBusy((current) => owner.current === originalOwner && serverSequence.current[name] === sequence ? { ...current, [name]: false } : current);
  };
  // The save replaces the whole list and the host applies it to the live
  // revision, so the edits are put on top of the list saved right now.
  const save = async () => {
    const originalOwner = owner.current, command = ++commandGeneration.current, edit = editGeneration.current;
    const submitted = clone(draftRef.current), submittedBase = clone(base.current);
    const current = () => mounted.current && owner.current === originalOwner && commandGeneration.current === command;
    setBusy(true); setError(null); setStatus(null);
    try {
      const view = await client.readConfig();
      if (!current()) return;
      const rows = rebaseServers(submittedBase, submitted, toDraft(view.mcp_servers));
      const receipt = await client.applyConfig({ expected_revision: view.revision, patch: { mcp_servers: configsForSave(rows) } });
      if (!current()) return;
      if (receipt.outcome !== 'applied' || receipt.resulting_revision === null) { setError(previous => current() ? (receipt.message || receipt.outcome) : previous); return; }
      const consumer = receipt.consumer_errors.length ? ` Consumer reported: ${receipt.consumer_errors.join(' · ')}` : '';
      setStatus(previous => current() ? `MCP servers saved.${consumer}` : previous);
      if (editGeneration.current === edit && originalOwner) resetDraft.current = { edit, command, owner: originalOwner };
      try { await originalOwner?.refresh(); } catch { /* Applied receipt remains distinct from read errors. */ }
    } catch (cause) { setError(previous => current() ? errorText(cause) : previous); }
    finally { setBusy(previous => current() ? false : previous); }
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
  const loadCatalog = async (name: string, offset = 0, refresh = false) => {
    const originalOwner = owner.current; const current = () => mounted.current && owner.current === originalOwner;
    const selection = selectedPages.current[name]; const rowKey = draftRef.current.find(row => row.name === name)?.draftKey;
    const sequence = beginServerOperation(name);
    try {
      // Only this explicit action may discover tools. It is never queued or replayed.
      if (refresh) await client.mcpCatalog({ server: name, offset, refresh: true });
      if (!current() || !shown.current || serverSequence.current[name] !== sequence || selectedPages.current[name] !== selection
        || !draftRef.current.some(row => row.draftKey === rowKey && row.name === name)) return;
      selectedPages.current[name] = offset;
      await refreshRuntime();
    } catch (cause) {
      if (current() && serverSequence.current[name] === sequence)
        setServerErrors(previous => current() && serverSequence.current[name] === sequence
          ? { ...previous, [name]: { kind: 'catalog', message: errorText(cause) } } : previous);
    } finally { if (current()) finishServerOperation(name, sequence, originalOwner); }
  };
  const locked = busy || refreshing;
  const anyServerBusy = Object.values(serverBusy).some(Boolean);
  return <section className="mcpServers" aria-labelledby="mcp-servers-heading">
    <header><h2 id="mcp-servers-heading">External MCP servers</h2><p title="Connections use host-managed MCP sessions. Host launches inherit the environment; configured sources name host variables.">Connections use host-managed MCP sessions.</p></header>
    {readError && <p role="alert" className="mcpServers__error">Settings read failed: <CodedMessage text={readError} /></p>}
    <div className="mcpServers__list">{draft.map((row) => {
      const observed = runtime.find((item) => item.name === row.name); const catalog = catalogs[row.name];
      const savedRow = saved.find((item) => item.draftKey === row.draftKey);
      const runtimeBusy = serverBusy[row.name] ?? false;
      const rowLocked = locked || runtimeBusy;
      const change = (patch: Partial<Draft>) => editDraft((items) => items.map((item) => item.draftKey === row.draftKey ? { ...item, ...patch } : item));
      return <article className="mcpServers__row" key={row.draftKey}>
        <header><h3>{row.name || 'New MCP server'}</h3><button disabled={rowLocked} type="button" onClick={() => editDraft((items) => items.filter((item) => item.draftKey !== row.draftKey))}>Remove</button></header>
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
        <div className="mcpServers__runtime"><strong>{statusLabel(observed)}</strong>{offersLine(observed) && <span>{offersLine(observed)}</span>}{!savedRow && <span>Not saved yet.</span>}{observed?.catalog_stale && <span>The tool list may be out of date.</span>}{observed?.cause && <span className="mcpServers__error">{observed.cause}</span>}{observed?.stderr_tail && <pre className="mcpServers__help">Server stderr (redacted, last 4 KB): {observed.stderr_tail}</pre>}{catalogErrors[row.name] && <span role="alert" className="mcpServers__error">Catalog read failed: {catalogErrors[row.name]}</span>}{serverErrors[row.name] && <span role="alert" className="mcpServers__error">This server operation failed: {serverErrors[row.name].message}</span>}</div>
        <div className="mcpServers__actions"><button disabled={locked || runtimeBusy || !row.name} type="button" onClick={() => void control('enable', row.name)}>Enable</button><button disabled={locked || runtimeBusy || !row.name} type="button" onClick={() => void control('disable', row.name)}>Disable</button><button disabled={locked || runtimeBusy || !row.name} type="button" onClick={() => void control('reconnect', row.name)}>Reconnect</button><button disabled={locked || runtimeBusy || !row.name} type="button" onClick={() => void loadCatalog(row.name, 0, true)}>Refresh catalog</button></div>
        {catalog && <div className="mcpServers__catalog"><p>{catalog.returned_count === catalog.tool_count ? `${catalog.tool_count} ${catalog.tool_count === 1 ? 'tool' : 'tools'}` : `Tools ${catalog.returned_count === 0 ? 0 : catalog.offset + 1}–${catalog.offset + catalog.returned_count} of ${catalog.tool_count}`}</p>{(observed?.catalog_stale || serverErrors[row.name]?.kind === 'catalog') && <p className="mcpServers__help">Showing the cached last-known catalog; latest catalog status: {serverErrors[row.name]?.kind === 'catalog' ? serverErrors[row.name].message : observed?.cause ?? 'stale'}.</p>}<ul>{catalog.tools.map((tool, index) => <li key={`${String(tool.name ?? index)}-${index}`}><strong>{typeof tool.name === 'string' ? tool.name : 'Unnamed tool'}</strong>{typeof tool.description === 'string' && <> <span>{tool.description}</span></>}</li>)}</ul>{catalog.next_offset !== null && <button disabled={rowLocked} type="button" onClick={() => void loadCatalog(row.name, catalog.next_offset ?? 0)}>More tools</button>}</div>}
      </article>;
    })}</div>
    <div className="mcpServers__actions"><span>{dirty ? 'Unsaved changes' : 'All changes saved'}</span><button disabled={locked || anyServerBusy} type="button" onClick={() => void readConfig(true).catch(() => undefined)}>Reload saved settings</button><button disabled={locked || anyServerBusy} type="button" onClick={() => editDraft((items) => [...items, blank()])}>Add server</button><button disabled={locked || anyServerBusy || !dirty} type="button" onClick={() => { base.current = saved; editDraft(() => clone(saved)); }}>Discard</button><button className="mcpServers__primary" disabled={locked || anyServerBusy || !dirty} type="button" onClick={() => void save()}>Save servers</button><button disabled={locked || runtimeRefreshing} type="button" onClick={() => void refreshRuntime().catch(() => undefined)}>{runtimeRefreshing ? 'Refreshing status…' : 'Refresh status'}</button></div>
    {error && <p role="alert" className="mcpServers__error"><CodedMessage text={error} /></p>}{status && <p role="status">{status}</p>}
  </section>;
}
