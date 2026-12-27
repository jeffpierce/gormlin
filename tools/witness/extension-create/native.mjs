// Native extension-create probe server (witness D).
//
// Serves two loopback pages (A and B) that Gormlin's extension-created tabs
// load, records main-world bridge / visibility / discard evidence posted from
// each page, and prints the worker's final scalar result. The first stdout
// line is the A URL; every later line is a bounded scalar. No external URLs,
// every request body and the whole run are bounded, and the server stays up
// until the result arrives (or the 120 s deadline).
import { createServer } from 'node:http';
import { randomBytes } from 'node:crypto';

const NONCE = randomBytes(16).toString('hex');
const BASE = '/native/' + NONCE;
const PAGE_URL = BASE + '/page';
const RESULT_URL = BASE + '/result';
const A_URL = BASE + '/A';
const B_URL = BASE + '/B';
const PAGE_BODY = /^([AB]):(clean|dirty):(visible|hidden):(true|false)$/;
const RESULT_BODY = /^(OK:[0-9]{1,10}:[0-9]{1,10}:[0-9]{1,10}|FAIL:[a-z0-9_.:-]{1,64})$/;
const MAX_BODY_BYTES = 512;
const MAX_RUNTIME_MS = 120000;

// One document for both tabs; the tag comes from the exact path it was served
// on, so the page never needs the nonce in its markup. Evidence is posted to
// the sibling /page path from the main world. Nothing is posted and no
// readiness is claimed before the window load event (the load-time sample),
// and dataset.nativeReady is set only after the server acknowledges. Later
// visibility changes are sampled again, but only once the page has loaded.
const PAGE_HTML = `<!doctype html>
<meta charset="utf-8">
<meta name="color-scheme" content="dark">
<title>Native tab probe</title>
<style>html,body{background:#121212;color:#e6e6e6;font-family:system-ui,sans-serif}</style>
<p id="state">probing</p>
<script>
(() => {
  const state = document.getElementById('state');
  const tag = location.pathname.slice(-1);
  if (tag !== 'A' && tag !== 'B') { state.textContent = 'unexpected path'; return; }
  const sibling = location.pathname.slice(0, -1) + 'page';
  let acks = 0;
  const report = async () => {
    const bridged = ('gormlinHost' in window) || ('__gormlinExtDone' in window);
    const body = tag
      + ':' + (bridged ? 'dirty' : 'clean')
      + ':' + (document.visibilityState === 'visible' ? 'visible' : 'hidden')
      + ':' + (document.wasDiscarded === true ? 'true' : 'false');
    try {
      const response = await fetch(sibling, { method: 'POST', cache: 'no-store', body });
      if (!response.ok) { state.textContent = body + ' rejected'; return; }
      acks += 1;
      document.documentElement.dataset.nativeReady = 'yes';
      state.textContent = body + ' ack ' + acks;
    } catch (error) {
      state.textContent = body + ' post failed';
    }
  };
  let loaded = false;
  const onLoad = () => { loaded = true; report(); };
  if (document.readyState === 'complete') onLoad();
  else window.addEventListener('load', onLoad, { once: true });
  document.addEventListener('visibilitychange', () => { if (loaded) report(); });
})();
</script>
`;

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    req.on('data', chunk => {
      size += chunk.length;
      if (size > MAX_BODY_BYTES) {
        reject(new Error('body too large'));
        req.destroy();
        return;
      }
      chunks.push(chunk);
    });
    req.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')));
    req.on('error', reject);
  });
}

let deadline = null;
let stopping = false;

function stop(code) {
  if (stopping) return;
  stopping = true;
  if (deadline !== null) clearTimeout(deadline);
  server.close();
  if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
  process.exitCode = code;
  // A lingering keep-alive socket must not outlive the probe; after the result
  // is flushed this hard exit keeps the witness inside its own deadline.
  setTimeout(() => process.exit(code), 2000).unref();
}

function send(res, status, text) {
  if (res.writableEnded || res.destroyed) return;
  res.writeHead(status, { 'Cache-Control': 'no-store', 'Content-Type': 'text/plain; charset=utf-8' });
  res.end(text);
}

function sendPage(res) {
  res.writeHead(200, { 'Cache-Control': 'no-store', 'Content-Type': 'text/html; charset=utf-8' });
  res.end(PAGE_HTML);
}

const server = createServer(async (req, res) => {
  const path = req.url;
  if (req.method === 'GET' && (path === A_URL || path === B_URL)) {
    sendPage(res);
    return;
  }
  if (req.method === 'POST' && path === PAGE_URL) {
    const body = await readBody(req).catch(() => null);
    if (body === null || !PAGE_BODY.test(body)) {
      send(res, 400, 'bad page evidence');
      return;
    }
    console.log('PAGE ' + body);
    send(res, 200, 'ack');
    return;
  }
  if (req.method === 'POST' && path === RESULT_URL) {
    const body = await readBody(req).catch(() => null);
    if (body === null || !RESULT_BODY.test(body)) {
      send(res, 400, 'bad result');
      return;
    }
    res.on('finish', () => stop(0));
    send(res, 200, 'ok');
    console.log('RESULT ' + body);
    return;
  }
  send(res, 404, 'not found');
});

server.on('error', error => {
  console.log('ERROR ' + String(error && error.code || 'listen').slice(0, 32));
  stop(1);
});

server.listen(0, '127.0.0.1', () => {
  const address = server.address();
  console.log('http://127.0.0.1:' + address.port + A_URL);
  deadline = setTimeout(() => {
    console.log('TIMEOUT no result');
    stop(1);
  }, MAX_RUNTIME_MS);
});
