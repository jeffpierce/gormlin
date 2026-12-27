// Leaf C of the native-embedded-tab feasibility probe (scratch witness,
// contract contracts/ram-native.md). The A page asks for a sibling B tab. This
// service worker creates B inactive in A's own window, proves both tabs are
// distinct and in that one window, activates B then A with onActivated
// receipts, removes B, re-queries A alone, pings A, and answers the A page with
// OK:<A>:<B>:<window> or FAIL:<stage>[:<token>] (lowercase, no spaces). Every
// wait shares one 20 s deadline. The unrelated `action: 'create'` handler at the end is
// unchanged.

const NATIVE_PAGE = /^http:\/\/127\.0\.0\.1:(\d{1,5})\/native\/([0-9a-f]{32})\/([AB])$/;
const NATIVE_BUDGET_MS = 20000;
const NATIVE_DIAGNOSTIC_MAX = 120;

// The A window must hold exactly the probe's own tabs: A alone, then A and B,
// then A alone again. Any other count fails at that stage.
const nativePending = new Map();

function nativePage(url) {
  const match = typeof url === 'string' ? NATIVE_PAGE.exec(url) : null;
  if (!match) return null;
  return { url, port: match[1], nonce: match[2], tag: match[3] };
}

function note(stage, detail) {
  console.info(`native-tab ${stage}${detail === undefined ? '' : ` ${detail}`}`);
}

// The answer is FAIL:<stage> or FAIL:<stage>:<token>, lowercase, no spaces: the
// token is only a literal this file chose. A raw error from Chrome goes to the
// worker console (bounded) and never into the answer.
function failure(stage, cause) {
  const raw = cause && cause.message !== undefined ? cause.message : String(cause ?? '');
  const token = typeof cause === 'string' ? cause.toLowerCase().replace(/[^a-z0-9_.-]/g, '').slice(0, 24) : '';
  note('fail', `${stage} ${raw}`.trim().slice(0, NATIVE_DIAGNOSTIC_MAX));
  return new Error(`FAIL:${stage}${token ? `:${token}` : ''}`);
}

function deadlineFrom(ms) {
  const at = performance.now() + ms;
  return { left: () => at - performance.now() };
}

function remaining(budget, stage) {
  const ms = budget.left();
  if (ms <= 0) throw failure(stage, 'timeout');
  return Math.ceil(ms);
}

// Start no operation after expiry. A fulfilled promise can beat an overdue
// timer in the microtask queue, so also check the clock when it settles.
async function before(start, budget, stage) {
  const ms = remaining(budget, stage);
  let timer;
  try {
    const timeout = new Promise((_, reject) => {
      timer = setTimeout(() => reject(failure(stage, 'timeout')), ms);
    });
    const operation = Promise.resolve(start()).catch(error => { throw failure(stage, error); });
    const value = await Promise.race([operation, timeout]);
    remaining(budget, stage);
    return value;
  } finally {
    clearTimeout(timer);
  }
}

function deferred() {
  let settle = () => {};
  const promise = new Promise(resolve => { settle = resolve; });
  return { promise, settle };
}

// Armed before the update so the activation event cannot be missed.
function waitActivated(tabId, ms) {
  return new Promise(resolve => {
    const finish = value => {
      clearTimeout(timer);
      chrome.tabs.onActivated.removeListener(onActivated);
      resolve(value);
    };
    const onActivated = info => { if (info && info.tabId === tabId) finish(true); };
    const timer = setTimeout(() => finish(false), ms);
    chrome.tabs.onActivated.addListener(onActivated);
  });
}

function reply(respond, text) {
  try {
    respond(text);
  } catch (error) {
    note('reply-lost', text.slice(0, 16));
  }
}

// The B page reports readiness; match it by nonce and A's window even when the
// message lands before chrome.tabs.create settles.
function settleNativeReady(sender) {
  const page = nativePage(sender && sender.url);
  if (!page || page.tag !== 'B' || !sender.tab || sender.frameId !== 0) {
    note('b', 'ignored');
    return;
  }
  const entry = nativePending.get(page.nonce);
  if (!entry) {
    note('b', 'no-a');
    return;
  }
  if (sender.url !== entry.bUrl) {
    entry.ready.settle({ ok: false, reason: 'url' });
    return;
  }
  if (sender.tab.windowId !== entry.windowId) {
    entry.ready.settle({ ok: false, reason: 'window' });
    return;
  }
  note('b', `${sender.tab.id} ${sender.tab.windowId}`);
  entry.ready.settle({ ok: true, tab: sender.tab });
}

async function activeState(windowId, activeId, idleId, budget, stage) {
  const tabs = await before(() => chrome.tabs.query({ windowId }), budget, stage);
  const active = tabs.find(tab => tab.id === activeId);
  const idle = tabs.find(tab => tab.id === idleId);
  if (!active || !active.active) throw failure(stage, 'not-active');
  if (idle && idle.active) throw failure(stage, 'still-active');
  return tabs;
}

async function nativeProbe(sender, page, entry) {
  const budget = entry.budget;
  const aId = sender.tab.id;
  const windowId = entry.windowId;
  try {
    note('a', `${aId} ${windowId}`);
    const initial = await before(() => chrome.tabs.query({ windowId }), budget, 'query-a');
    const firstA = initial.filter(tab => tab.url === page.url);
    if (firstA.length !== 1 || firstA[0].id !== aId) throw failure('query-a', `a${firstA.length}`);
    if (initial.length !== 1) throw failure('query-a', `tabs${initial.length}`);
    if (!firstA[0].active) throw failure('query-a', 'inactive');

    const created = await before(() => chrome.tabs.create({ url: entry.bUrl, active: false, windowId }), budget, 'create-b');
    const ready = await before(() => entry.ready.promise, budget, 'ready-b');
    if (!ready.ok) throw failure('ready-b', ready.reason);
    if (!created || typeof created.id !== 'number') throw failure('create-b', 'no-id');
    if (created.id === aId) throw failure('create-b', 'duplicate-id');
    if (created.windowId !== windowId) throw failure('create-b', 'other-window');
    const bId = created.id;
    if (ready.tab.id !== bId) throw failure('ready-b', 'other-tab');
    if (ready.tab.windowId !== windowId) throw failure('ready-b', 'other-window');

    const pair = await before(() => chrome.tabs.query({ windowId }), budget, 'query-b');
    const byId = new Map(pair.map(tab => [tab.id, tab]));
    const aPair = byId.get(aId);
    const bPair = byId.get(bId);
    if (!aPair || !bPair) throw failure('query-b', `tabs${pair.length}`);
    if (!aPair.active) throw failure('query-b', 'a-inactive');
    if (bPair.active) throw failure('query-b', 'b-active');
    const aSeen = pair.filter(tab => tab.url === page.url).length;
    const bSeen = pair.filter(tab => tab.url === entry.bUrl).length;
    if (aSeen !== 1 || bSeen !== 1) throw failure('query-b', `a${aSeen}b${bSeen}`);
    if (pair.length !== 2) throw failure('query-b', `tabs${pair.length}`);

    const bArmed = waitActivated(bId, remaining(budget, 'activate-b'));
    await before(() => chrome.tabs.update(bId, { active: true }), budget, 'activate-b');
    if (!(await before(() => bArmed, budget, 'activate-b'))) throw failure('activate-b', 'no-event');
    await activeState(windowId, bId, aId, budget, 'activate-b');

    const aArmed = waitActivated(aId, remaining(budget, 'activate-a'));
    await before(() => chrome.tabs.update(aId, { active: true }), budget, 'activate-a');
    if (!(await before(() => aArmed, budget, 'activate-a'))) throw failure('activate-a', 'no-event');
    await activeState(windowId, aId, bId, budget, 'activate-a');

    await before(() => chrome.tabs.remove(bId), budget, 'remove-b');
    const after = await before(() => chrome.tabs.query({ windowId }), budget, 'query-a-only');
    const aOnly = after.filter(tab => tab.url === page.url);
    if (aOnly.length !== 1 || aOnly[0].id !== aId) throw failure('query-a-only', `a${aOnly.length}`);
    if (after.some(tab => tab.url === entry.bUrl)) throw failure('query-a-only', 'b-remains');
    if (after.length !== 1) throw failure('query-a-only', `tabs${after.length}`);

    const pong = await before(() => chrome.tabs.sendMessage(aId, { ping: true }), budget, 'ping-a');
    if (pong !== 'alive') throw failure('ping-a', 'reply');

    remaining(budget, 'answer');
    return `OK:${aId}:${bId}:${windowId}`;
  } catch (error) {
    const text = error && typeof error.message === 'string' ? error.message : '';
    if (text.startsWith('FAIL:')) return text;
    return failure('probe', error).message;
  } finally {
    nativePending.delete(page.nonce);
  }
}

chrome.runtime.onMessage.addListener((request, sender, respond) => {
  if (!request) return false;
  if (request.nativeTab === 'B') {
    settleNativeReady(sender);
    return false;
  }
  if (request.nativeTab !== 'A') return false;
  const page = nativePage(sender && sender.url);
  if (!page || page.tag !== 'A' || !sender.tab || sender.frameId !== 0) {
    reply(respond, failure('sender', 'not-a-page').message);
    return true;
  }
  if (nativePending.has(page.nonce)) {
    reply(respond, failure('busy').message);
    return true;
  }
  const entry = {
    budget: deadlineFrom(NATIVE_BUDGET_MS),
    nonce: page.nonce,
    windowId: sender.tab.windowId,
    bUrl: page.url.slice(0, -1) + 'B',
    ready: deferred(),
  };
  nativePending.set(page.nonce, entry);
  nativeProbe(sender, page, entry).then(
    answer => {
      if (answer.startsWith('OK:') && entry.budget.left() <= 0) answer = failure('answer', 'timeout').message;
      reply(respond, answer);
      note('answer', answer.slice(0, 40));
    },
    error => reply(respond, failure('probe', error).message),
  );
  return true;
});

async function create({ api, url, incognito, updateUrl, updateDelayMs = 0 }) {
  const options = url === undefined ? {} : { url };
  if (api === 'tabs') {
    const tab = await chrome.tabs.create(options);
    if (updateUrl !== undefined) {
      if (updateDelayMs > 0) await new Promise(resolve => setTimeout(resolve, updateDelayMs));
      await chrome.tabs.update(tab.id, { url: updateUrl });
    }
    return { tabId: tab.id, windowId: tab.windowId };
  }
  if (api === 'windows') {
    if (incognito) options.incognito = true;
    const window = await chrome.windows.create(options);
    return { tabId: window?.tabs?.[0]?.id, windowId: window?.id };
  }
  throw new Error(`Unknown create API ${api}`);
}

chrome.runtime.onMessage.addListener((request, _sender, respond) => {
  if (request.action !== 'create') return false;
  create(request).then(result => respond({
    ...result,
    workerBranding: { ua: navigator.userAgent, brands: navigator.userAgentData?.brands },
  }), error => respond({ error: error.message }));
  return true;
});
