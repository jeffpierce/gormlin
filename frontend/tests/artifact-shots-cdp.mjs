// One headless Edge driven over the DevTools protocol for the artifact render harness (artifact-shots.mjs). Each shot is
// a fresh tab with the view's size. A navigation an artifact frame starts is cancelled the way the app's CEF shell does it
// (internal/browser/cef/shim_artifact_navigation.c): a frame named gormlin-artifact-preview-* may load only its
// about:srcdoc page, anything else is aborted (the frame keeps the artifact) and the page gets the
// gormlin-artifact-navigation-blocked event naming that frame. --navigation allow lets the frame go (the old harness).
import { spawn } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const sleep = (ms) => new Promise((ok) => setTimeout(ok, ms));
const within = (promise, ms, fallback) => Promise.race([promise, sleep(ms).then(() => fallback)]);
const PREFIX = 'gormlin-artifact-preview-';

class Cdp {
  constructor(ws) {
    this.ws = ws; this.next = 0; this.pending = new Map(); this.listeners = new Set();
    ws.onmessage = (event) => {
      const msg = JSON.parse(String(event.data));
      const wait = msg.id !== undefined ? this.pending.get(msg.id) : undefined;
      if (wait) { this.pending.delete(msg.id); if (msg.error) wait.fail(new Error(`${wait.method}: ${msg.error.message}`)); else wait.ok(msg.result); return; }
      for (const listen of this.listeners) listen(msg);
    };
  }
  send(method, params = {}, sessionId) {
    const id = ++this.next;
    this.ws.send(JSON.stringify(sessionId ? { id, method, params, sessionId } : { id, method, params }));
    return new Promise((ok, fail) => this.pending.set(id, { ok, fail, method }));
  }
  on(listen) { this.listeners.add(listen); return () => this.listeners.delete(listen); }
}

/** Starts headless Edge on a port the OS picks (read back from DevToolsActivePort) and connects to it. */
export async function launchEdge(edge, profile) {
  const child = spawn(edge, ['--headless=new', '--disable-gpu', '--hide-scrollbars', '--no-first-run', '--mute-audio', `--user-data-dir=${profile}`,
    '--remote-debugging-port=0', '--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1', 'about:blank'], { stdio: 'ignore' });
  const file = join(profile, 'DevToolsActivePort');
  for (let i = 0; i < 300 && !existsSync(file); i += 1) await sleep(100);
  if (!existsSync(file)) { child.kill(); throw new Error('Edge wrote no DevToolsActivePort'); }
  await sleep(100);
  const [port, path] = readFileSync(file, 'utf8').split('\n').map((line) => line.trim());
  const ws = new WebSocket(`ws://127.0.0.1:${port}${path}`);
  await new Promise((ok, fail) => { ws.onopen = ok; ws.onerror = fail; });
  const cdp = new Cdp(ws);
  return { cdp, close: async () => { try { await within(cdp.send('Browser.close'), 3000); } catch { /* already gone */ } ws.close(); await sleep(300); if (child.exitCode === null) child.kill(); } };
}

/**
 * Opens url in a new tab of width x height and waits for its load event plus settleMs. The tab knows its sessions (the
 * page and any frame in its own process), which artifact frame navigations it cancelled or let through, and can list
 * the artifact frames by their iframe's name.
 */
export async function openTab(cdp, url, width, height, { navigation = 'cancel', settleMs = 500 } = {}) {
  const { targetId } = await cdp.send('Target.createTarget', { url: 'about:blank' });
  const { sessionId } = await cdp.send('Target.attachToTarget', { targetId, flatten: true });
  const tab = { targetId, sessionId, sessions: new Set([sessionId]), ready: new Set([sessionId]), blocked: [], allowed: [], main: '' };
  let loaded = null; const loadedOnce = new Promise((ok) => { loaded = ok; });
  const setup = async (session) => {
    await cdp.send('Page.enable', {}, session);
    await cdp.send('Fetch.enable', { patterns: [{ urlPattern: '*', resourceType: 'Document', requestStage: 'Request' }] }, session);
    await cdp.send('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: true, flatten: true }, session);
  };
  // The name of the iframe element that owns frameId, read in the page that holds it (works for a frame in any process).
  const ownerName = async (frameId) => {
    try {
      const { backendNodeId } = await cdp.send('DOM.getFrameOwner', { frameId }, sessionId);
      const { object } = await cdp.send('DOM.resolveNode', { backendNodeId }, sessionId);
      const out = await cdp.send('Runtime.callFunctionOn', { objectId: object.objectId, functionDeclaration: 'function(){return String(this.name||"")}', returnByValue: true }, sessionId);
      return out.result.value ?? '';
    } catch { return ''; }
  };
  const paused = async (session, p) => {
    const name = p.frameId === tab.main ? '' : await within(ownerName(p.frameId), 3000, '');
    const artifactFrame = name.startsWith(PREFIX);
    if (!artifactFrame || navigation === 'allow') {
      if (artifactFrame) tab.allowed.push({ frame: name, url: p.request.url });
      await cdp.send('Fetch.continueRequest', { requestId: p.requestId }, session).catch(() => {});
      return;
    }
    // As the shell's OnBeforeBrowse: cancel, then tell the page which frame it was.
    tab.blocked.push({ frame: name, url: p.request.url });
    await cdp.send('Fetch.failRequest', { requestId: p.requestId, errorReason: 'Aborted' }, session).catch(() => {});
    const event = `window.dispatchEvent(new CustomEvent('gormlin-artifact-navigation-blocked',{detail:{frame:${JSON.stringify(name)}}}))`;
    await cdp.send('Runtime.evaluate', { expression: event }, sessionId).catch(() => {});
  };
  const off = cdp.on((msg) => {
    if (!msg.sessionId || !tab.sessions.has(msg.sessionId)) return;
    const p = msg.params ?? {};
    if (msg.method === 'Target.attachedToTarget') {
      tab.sessions.add(p.sessionId);
      void setup(p.sessionId).catch(() => {}).finally(() => { void cdp.send('Runtime.runIfWaitingForDebugger', {}, p.sessionId).catch(() => {}).finally(() => tab.ready.add(p.sessionId)); });
    } else if (msg.method === 'Page.frameNavigated' && !p.frame.parentId && msg.sessionId === sessionId) tab.main = p.frame.id;
    else if (msg.method === 'Page.loadEventFired' && msg.sessionId === sessionId) loaded();
    else if (msg.method === 'Fetch.requestPaused') void paused(msg.sessionId, p);
  });
  await setup(sessionId);
  await cdp.send('DOM.enable', {}, sessionId);
  await cdp.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false }, sessionId);
  await cdp.send('Page.navigate', { url }, sessionId);
  await within(loadedOnce, 30000);
  await sleep(settleMs);
  /** Every iframe in the page: its frame id, name and current url. */
  tab.iframes = async () => {
    const { result } = await cdp.send('Runtime.evaluate', { expression: 'Array.from(document.querySelectorAll("iframe"))' }, sessionId);
    const { result: props } = await cdp.send('Runtime.getProperties', { objectId: result.objectId, ownProperties: true }, sessionId);
    const out = [];
    for (const prop of props) {
      if (!/^\d+$/.test(prop.name)) continue;
      const { node } = await cdp.send('DOM.describeNode', { objectId: prop.value.objectId }, sessionId);
      const attrs = node.attributes ?? []; const at = attrs.indexOf('name');
      out.push({ frameId: node.frameId, name: at >= 0 ? attrs[at + 1] : '' });
    }
    return out;
  };
  tab.close = async () => { off(); await cdp.send('Target.closeTarget', { targetId }).catch(() => {}); };
  return tab;
}

/** Runs source (a function's text, called with arg) in the top page, or in an isolated world of one frame (any process). */
export function evaluate(cdp, tab, source, arg, frameId) {
  return within(evaluateIn(cdp, tab, source, arg, frameId), 8000, { error: 'evaluate timed out after 8 s' });
}
async function evaluateIn(cdp, tab, source, arg, frameId) {
  const expression = `(${source})(${JSON.stringify(arg ?? null)})`;
  if (frameId) {
    let last = 'no session holds the frame';
    for (const session of [...tab.ready].reverse()) {
      try {
        const { executionContextId: contextId } = await cdp.send('Page.createIsolatedWorld', { frameId, worldName: 'artifact-shots' }, session);
        const out = await cdp.send('Runtime.evaluate', { expression, contextId, returnByValue: true, awaitPromise: true }, session);
        return out.exceptionDetails ? { error: out.exceptionDetails.exception?.description ?? out.exceptionDetails.text } : out.result.value;
      } catch (cause) { last = String(cause.message ?? cause); }
    }
    return { error: last };
  }
  const out = await cdp.send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true }, tab.sessionId);
  return out.exceptionDetails ? { error: out.exceptionDetails.exception?.description ?? out.exceptionDetails.text } : out.result.value;
}

/**
 * Clicks every [data-shots-click] element inside the tab's artifact frames with a real mouse press at its center (as the
 * operator would), or with element.click() when it is outside the view. Returns what it clicked and how.
 */
export async function clickMarked(cdp, tab) {
  const done = [];
  for (const frame of await tab.iframes()) {
    if (!frame.name.startsWith(PREFIX)) continue;
    const spots = await evaluate(cdp, tab, "function(){return Array.from(document.querySelectorAll('[data-shots-click]'),function(el){var r=el.getBoundingClientRect();return {x:r.left+r.width/2,y:r.top+r.height/2}})}", null, frame.frameId);
    if (!Array.isArray(spots) || !spots.length) continue;
    const box = await evaluate(cdp, tab, `function(){var f=document.querySelector('iframe[name="${frame.name}"]');if(!f)return null;var r=f.getBoundingClientRect();return {x:r.left,y:r.top,w:innerWidth,h:innerHeight}}`);
    for (const spot of spots) {
      const x = box ? box.x + spot.x : -1; const y = box ? box.y + spot.y : -1;
      if (box && x > 0 && y > 0 && x < box.w && y < box.h) {
        for (const type of ['mousePressed', 'mouseReleased']) await cdp.send('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1 }, tab.sessionId);
        done.push({ frame: frame.name, how: 'mouse', x: Math.round(x), y: Math.round(y) });
      } else {
        await evaluate(cdp, tab, "function(){document.querySelectorAll('[data-shots-click]').forEach(function(el){el.click()})}", null, frame.frameId);
        done.push({ frame: frame.name, how: 'element.click (outside the view)' });
      }
    }
  }
  return done;
}

/** Script and task time (ms) every session of the tab spent over ms of idle: what the pages keep doing on their own. */
export async function idleCost(cdp, tab, ms) {
  const sum = async () => { let script = 0; let task = 0;
    for (const session of tab.ready) { try { await cdp.send('Performance.enable', {}, session); const { metrics } = await cdp.send('Performance.getMetrics', {}, session);
      for (const m of metrics) { if (m.name === 'ScriptDuration') script += m.value; if (m.name === 'TaskDuration') task += m.value; } } catch { /* a session that has gone */ } }
    return { script, task }; };
  const a = await sum(); await sleep(ms); const b = await sum();
  return { window_ms: ms, script_ms: Math.round((b.script - a.script) * 1000), task_ms: Math.round((b.task - a.task) * 1000) };
}

export async function screenshot(cdp, tab) {
  const { data } = await cdp.send('Page.captureScreenshot', { format: 'png' }, tab.sessionId);
  return Buffer.from(data, 'base64');
}
