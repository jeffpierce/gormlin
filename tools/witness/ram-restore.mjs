// Witness page server for the RAM restore arms: one origin for four launches,
// invoked as `node tools/witness/ram-restore.mjs <root>`. Writes only under
// <root>: port.txt, per launch <root>/arm-<launch> the pair get-<tab> and
// ack-<tab> with one 32-char hex nonce each, and server-failure with the first
// fixed failure token. A served page holds 8 MiB of synthetic data
// (globalThis.ramBytes, every byte 73) and posts its nonce back as
// /ack/<launch>/<tab>/<nonce>, so a tab is counted twice: served, then
// acknowledged. The Go side proves URL, nonce and canaries on the real
// renderer; this file only has to be exact, counted and closable.
//
// A URL matches only as the exact raw request string. Duplicates, unexpected
// or malformed requests, write failures and undrained operations all end this
// process nonzero with one static stage token; no request data, path or
// exception text is ever printed.
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';

const root = process.argv[2];
const TOKEN_FILE = 'server-failure';
const TOKEN_PATTERN = /^stage=[a-z][a-z0-9-]* cause=[a-z0-9_]+$/;
let failureToken = '';

const bail = (token, code) => { writeToken(token); process.exit(code); };

if (typeof root !== 'string' || root.length === 0) bail('stage=args cause=missing_root', 64);
try {
  if (!fs.statSync(root).isDirectory()) bail('stage=args cause=root_not_directory', 64);
} catch {
  bail('stage=args cause=root_unreadable', 64);
}

const HELD_BYTES = 8 * 1024 * 1024;
const FILL_BYTE = 73;
const TABS = 7;
const FIRST_LAUNCH = 1;
const LAST_LAUNCH = 4;
const MAX_REQUESTS = 128;
const MAX_SOCKETS = 32;
const MAX_HEADERS = 50;
const LIFETIME_MS = 380_000; // the contract caps the server at 390 s
const DRAIN_MS = 4_000;
const PAGE_PATH = /^\/p\/([0-9])\/([0-9])$/;
const ACK_PATH = /^\/ack\/([0-9])\/([0-9])\/([0-9a-f]{32})$/;
const base = { 'Cache-Control': 'no-store', Connection: 'close' };
const HTML = { ...base, 'Content-Type': 'text/html; charset=utf-8' };
const PLAIN = { ...base, 'Content-Type': 'text/plain; charset=utf-8' };
const EMPTY = { ...base };

const page = (launch, tab, nonce) => `<!doctype html>
<meta charset="utf-8">
<link rel="icon" href="data:,">
<title>ram restore ${launch}/${tab}</title>
<body>ram restore ${launch}/${tab}
<script>
globalThis.ramNonce = "${nonce}";
globalThis.ramBytes = new Uint8Array(${HELD_BYTES});
globalThis.ramBytes.fill(${FILL_BYTE});
fetch("/ack/${launch}/${tab}/${nonce}", { method: "POST" }).catch(function () {});
</script>
`;

let server = null;
let lifetime = null;
let handled = 0;
let failed = false;
let closing = false;
let publishSeq = 0;
const issued = new Map(); // "launch/tab" -> the nonce of its one served page
const acked = new Set(); // "launch/tab" -> that page confirmed the nonce
const sockets = new Set();
const used = new Set(); // sockets that carried at least one request
const launchDir = (launch) => path.join(root, 'arm-' + launch);

// Publish through a unique sibling temp then rename so no reader sees a
// half-written value; the value is UTF-8 without a BOM or trailing newline.
const publish = (dir, name, value) => {
  publishSeq += 1;
  const temp = path.join(dir, '.pub-' + process.pid + '-' + publishSeq + '.tmp');
  fs.writeFileSync(temp, value, { encoding: 'utf8', flag: 'wx' });
  fs.renameSync(temp, path.join(dir, name));
};

// The runner sees only an exit code, so the first fixed stage/cause token is
// also published under Root: exact ASCII, no newline, exclusive creation. Best
// effort, and never through publish(), so a failed write cannot recurse.
function writeTokenFile(token) {
  if (typeof root !== 'string' || root === '' || !TOKEN_PATTERN.test(token)) return;
  try { fs.writeFileSync(path.join(root, TOKEN_FILE), token, { encoding: 'utf8', flag: 'wx' }); }
  catch { /* Already written, or Root gone; the nonzero exit still reports. */ }
}

function writeToken(token) {
  if (failureToken !== '') return;
  failureToken = token;
  writeTokenFile(token);
  process.stderr.write('ram-restore: ' + token + '\n');
}

// Only a body-less request is served: the page's own POST, a page GET and the
// stop signal all carry no body, so any byte here is a client we do not know.
const bodiless = (req) => {
  const length = req.headers['content-length'];
  if (length !== undefined && length !== '0') return false;
  return req.headers['transfer-encoding'] === undefined;
};

function shutdown(code) {
  if (closing) return;
  closing = true;
  if (lifetime !== null) clearTimeout(lifetime);
  if (server === null || !server.listening) process.exit(failed ? 1 : code);
  server.close(() => process.exit(failed ? 1 : code));
  // A bare preconnect must not hold a clean stop open; a served socket closes
  // itself after its response. But a socket that sent bytes without completing
  // headers is an incomplete request: latch it, then stop waiting for it.
  const reap = setTimeout(() => {
    for (const socket of sockets) {
      if (!used.has(socket) && socket.bytesRead > 0) {
        failed = true;
        writeToken('stage=serve cause=incomplete_headers');
      }
      if (!used.has(socket)) socket.destroy();
    }
  }, 500);
  reap.unref();
  // A connection still open after the grace is undrained, not a reason to wait.
  setTimeout(() => {
    failed = true;
    writeToken('stage=stop cause=undrained');
    for (const socket of sockets) socket.destroy();
    process.exit(1);
  }, DRAIN_MS);
}

const failNow = (token) => {
  failed = true;
  writeToken(token);
  shutdown(1);
};

const reject = (req, res, token) => {
  try {
    res.writeHead(500, PLAIN);
    res.end();
  } catch {
    // Already broken; shutdown below still ends this process.
  }
  req.resume();
  failNow(token);
};

function servePage(req, res, launch, tab) {
  if (req.method !== 'GET') return reject(req, res, 'stage=serve cause=page_method');
  if (!bodiless(req)) return reject(req, res, 'stage=serve cause=page_body');
  const key = launch + '/' + tab;
  if (issued.has(key)) return reject(req, res, 'stage=serve cause=duplicate_get');
  if (issued.size >= LAST_LAUNCH * TABS) return reject(req, res, 'stage=serve cause=get_budget');
  const nonce = crypto.randomBytes(16).toString('hex');
  issued.set(key, nonce);
  try {
    publish(launchDir(launch), 'get-' + tab, nonce);
  } catch {
    return reject(req, res, 'stage=serve cause=get_write');
  }
  res.writeHead(200, HTML);
  res.end(page(launch, tab, nonce));
}

function serveAck(req, res, launch, tab, nonce) {
  if (req.method !== 'POST') return reject(req, res, 'stage=serve cause=ack_method');
  if (!bodiless(req)) return reject(req, res, 'stage=serve cause=ack_body');
  const key = launch + '/' + tab;
  const handed = issued.get(key);
  if (handed === undefined) return reject(req, res, 'stage=serve cause=ack_unexpected');
  if (acked.has(key)) return reject(req, res, 'stage=serve cause=duplicate_ack');
  if (handed !== nonce) return reject(req, res, 'stage=serve cause=ack_nonce');
  acked.add(key);
  try {
    publish(launchDir(launch), 'ack-' + tab, nonce);
  } catch {
    return reject(req, res, 'stage=serve cause=ack_write');
  }
  res.writeHead(204, EMPTY);
  res.end();
}

function serveStop(req, res) {
  if (req.method !== 'POST') return reject(req, res, 'stage=serve cause=stop_method');
  if (!bodiless(req)) return reject(req, res, 'stage=serve cause=stop_body');
  res.writeHead(200, PLAIN);
  res.end();
  shutdown(0);
}

const valid = (launch, tab) => launch >= FIRST_LAUNCH && launch <= LAST_LAUNCH && tab < TABS;

function route(req, res) {
  const url = req.url;
  if (url === '/stop') return serveStop(req, res);
  const pageMatch = PAGE_PATH.exec(url);
  if (pageMatch !== null) {
    if (!valid(Number(pageMatch[1]), Number(pageMatch[2]))) {
      return reject(req, res, 'stage=serve cause=route');
    }
    return servePage(req, res, Number(pageMatch[1]), Number(pageMatch[2]));
  }
  const ackMatch = ACK_PATH.exec(url);
  if (ackMatch !== null) {
    if (!valid(Number(ackMatch[1]), Number(ackMatch[2]))) {
      return reject(req, res, 'stage=serve cause=route');
    }
    return serveAck(req, res, Number(ackMatch[1]), Number(ackMatch[2]), ackMatch[3]);
  }
  return reject(req, res, 'stage=serve cause=route');
}

// The only clean ending is one we wrote: a response that closes before its
// bytes reached the socket is undrained, and request and response errors fail.
const closeCheck = (res) => {
  if (!res.writableFinished) failNow('stage=serve cause=premature_close');
};

server = http.createServer((req, res) => {
  handled += 1;
  used.add(req.socket);
  // Bytes are drained before any answer; an abandoned request or response
  // that closes before it finished is a failure, never a quiet exit.
  req.on('aborted', () => failNow('stage=serve cause=aborted'));
  req.on('error', () => failNow('stage=serve cause=request_error'));
  res.on('error', () => failNow('stage=serve cause=response_error'));
  res.on('close', () => closeCheck(res));
  if (handled > MAX_REQUESTS) return reject(req, res, 'stage=serve cause=budget');
  if (closing) return reject(req, res, 'stage=serve cause=late');
  req.on('end', () => {
    try {
      route(req, res);
    } catch {
      reject(req, res, 'stage=serve cause=unexpected_failure');
    }
  });
  req.resume();
});

// One request per socket, so no idle keep-alive socket outlives its response.
server.maxHeadersCount = MAX_HEADERS;
server.headersTimeout = 10_000;
server.requestTimeout = 15_000;
server.keepAliveTimeout = 1_000;
server.maxRequestsPerSocket = 1;

server.on('connection', (socket) => {
  sockets.add(socket);
  socket.on('close', () => {
    // Node can close an incomplete-header socket on its own (idle or header
    // timeout); those bytes still never got an answer, so latch it before the
    // bookkeeping forgets the socket. Zero bytes is a permitted speculative one.
    if (!used.has(socket) && socket.bytesRead > 0) {
      failed = true;
      writeToken('stage=serve cause=incomplete_headers');
    }
    sockets.delete(socket);
    used.delete(socket);
  });
  if (sockets.size > MAX_SOCKETS) { socket.destroy(); failNow('stage=serve cause=connection_budget'); }
});

// A socket that breaks while this server reads or answers it is undrained in
// every phase, the drain included; a dropped second request fails closed too.
const failSocket = (socket, token) => {
  try { socket.destroy(); } catch { /* Already gone; the failure below is the point. */ }
  failNow(token);
};

server.on('clientError', (error, socket) => failSocket(socket, 'stage=serve cause=client_error'));

// One request per socket: Node drops a pipelined second one unread; that drop fails here.
server.on('dropRequest', (request, socket) => failSocket(socket, 'stage=serve cause=drop_request'));

server.on('requestTimeout', () => failNow('stage=serve cause=timeout'));
server.on('error', () => bail('stage=listen cause=failed', 70));

server.listen(0, '127.0.0.1', () => {
  const address = server.address();
  const port = address !== null && typeof address === 'object' ? String(address.port) : '';
  if (port === '') bail('stage=port cause=unbound', 70);
  try { publish(root, 'port.txt', port); }
  catch { bail('stage=port cause=write_failed', 70); }
  lifetime = setTimeout(() => bail('stage=life cause=expired', 1), LIFETIME_MS);
  lifetime.unref();
});

process.on('SIGTERM', () => failNow('stage=stop cause=signal'));
process.on('SIGINT', () => failNow('stage=stop cause=signal'));
process.on('uncaughtException', () => bail('stage=serve cause=unexpected_failure', 70));
process.on('unhandledRejection', () => bail('stage=serve cause=unexpected_failure', 70));
