import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { MCPServersSettings } = await vite.ssrLoadModule('/src/admin/MCPServersSettings.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const settle = () => new Promise((resolve) => setTimeout(resolve, 10));

test('opening MCP settings quietly refreshes stale catalogs without a warning row', async () => {
  const refreshes = [];
  const client = {
    subscribeEvents: () => () => undefined,
    uiEvent: async () => undefined,
    readConfig: async () => ({ revision: 1, mcp_servers: [{ name: 'remote-tools', enabled: true, transport: 'stdio', command: 'server', arguments: [] }] }),
    mcpStatus: async () => ({ observed_at: '2026-10-16T20:00:00Z', servers: [{ name: 'remote-tools', transport: 'stdio', saved_enabled: true,
      runtime_enabled: true, state: 'connected', generation: 1, config_revision: 1, catalog_count: 2, catalog_stale: true, observed_at: '2026-10-16T20:00:00Z' }] }),
    mcpCatalog: async (query) => { refreshes.push(query); return { server: query.server, tool_count: 2, offset: query.offset, returned_count: 2,
      catalog_bytes: 10, omitted_count: 0, next_offset: null, truncated: false, tools: [{ name: 'one' }, { name: 'two' }] }; },
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(MCPServersSettings, { client, visible: true }))); await settle(); });
    const refreshButton = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Refresh catalog');
    for (let wait = 0; refreshButton.disabled && wait < 20; wait += 1)
      await act(async () => { await settle(); });
    assert.equal(refreshButton.disabled, false, 'the catalog button is available after the opening read');
    await act(async () => { refreshButton.click(); await settle(); });
    for (let wait = 0; !document.querySelector('.mcpServers__catalog') && wait < 60; wait += 1)
      await act(async () => { await settle(); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /one.*two/);
    assert.doesNotMatch(text, /The tool list may be out of date|Showing the cached last-known catalog|latest catalog status:\s*stale/);
    assert.deepEqual(refreshes.map(({ server, offset, refresh }) => [server, offset, refresh]), [['remote-tools', 0, true], ['remote-tools', 0, true], ['remote-tools', 0, undefined]]);
  } finally { await act(async () => { flushSync(() => root.unmount()); }); }
});


test('a slow automatic catalog refresh does not delay the current catalog page read', async () => {
  let stale = false;
  let autoRefreshStarted = false;
  let resolveAutoRefresh;
  const pendingAutoRefresh = new Promise((resolve) => { resolveAutoRefresh = resolve; });
  let pageReads = 0;
  const pageFor = (query) => ({ server: query.server, tool_count: 1, offset: query.offset, returned_count: 1,
    catalog_bytes: 5, omitted_count: 0, next_offset: null, truncated: false, tools: [{ name: 'one' }] });
  const client = {
    subscribeEvents: () => () => undefined,
    uiEvent: async () => undefined,
    readConfig: async () => ({ revision: 1, mcp_servers: [{ name: 'remote-tools', enabled: true, transport: 'stdio', command: 'server', arguments: [] }] }),
    mcpStatus: async () => ({ observed_at: '2026-10-16T20:00:00Z', servers: [{ name: 'remote-tools', transport: 'stdio', saved_enabled: true,
      runtime_enabled: true, state: 'connected', generation: 1, config_revision: 1, catalog_count: 1, catalog_stale: stale, observed_at: '2026-10-16T20:00:00Z' }] }),
    mcpCatalog: async (query) => {
      if (query.refresh && stale) {
        autoRefreshStarted = true;
        return pendingAutoRefresh;
      }
      if (query.refresh) return pageFor(query);
      pageReads += 1;
      return pageFor(query);
    },
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(MCPServersSettings, { client, visible: true }))); await settle(); });
    const refreshButton = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Refresh catalog');
    await act(async () => {
      refreshButton.click();
      for (let wait = 0; pageReads === 0 && wait < 60; wait += 1) await settle();
    });
    assert.ok(pageReads > 0, 'an opened catalog page is read before the stale state');
    const previousReads = pageReads;
    stale = true;
    await act(async () => { window.dispatchEvent(new Event('gormlin.config.changed')); await settle(); });
    for (let wait = 0; !autoRefreshStarted && wait < 40; wait += 1)
      await act(async () => { await settle(); });
    assert.equal(autoRefreshStarted, true, 'opening the pane starts its quiet refresh');
    for (let wait = 0; pageReads === previousReads && wait < 40; wait += 1)
      await act(async () => { await settle(); });
    assert.ok(pageReads > previousReads, 'a slow automatic refresh must not block the catalog page read');
  } finally {
    resolveAutoRefresh(pageFor({ server: 'remote-tools', offset: 0 }));
    await act(async () => { for (let wait = 0; wait < 10; wait += 1) await settle(); });
    await act(async () => { flushSync(() => root.unmount()); });
  }
});


test.after(async () => { await vite.close(); dom.window.close(); });
