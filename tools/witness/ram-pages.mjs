// Witness page server for the RAM arms. One origin for six arm launches.
// argv[2] is the only writable directory: port.txt (atomic, once listening)
// and acks-<launch>.txt (one ack digit per line, in arrival order).
// A served page commits and retains 8 MiB before it acknowledges, so a loaded
// tab costs measurably more than about:blank and every load is countable.
// No console output except static startup failures.
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';

const root = process.argv[2];
if (typeof root !== 'string' || root.length === 0) {
  process.stderr.write('usage: ram-pages.mjs <directory>\n');
  process.exit(64);
}

const LIFETIME_MS = 420_000;
// A hard lifetime cap is never an orderly /stop, even during close.
setTimeout(() => process.exit(1), LIFETIME_MS).unref();
const MAX_REQUESTS = 512;
const LAUNCHES = 6;
const PAGES = 7;
const HELD_BYTES = 8 * 1024 * 1024;
const TOUCH_STRIDE = 4096;

const page = (launch, index) => `<!doctype html>
<meta charset="utf-8">
<title>ram page ${launch}/${index}</title>
<body>ram page ${launch}/${index}
<script>
window.addEventListener('load', function () {
  var held = new Uint8Array(${HELD_BYTES});
  for (var at = 0; at < held.length; at += ${TOUCH_STRIDE}) held[at] = at & 0xff;
  window.ramHeld = held;
  fetch('/ack/${launch}/${index}', { method: 'POST' }).catch(function () {});
});
</script>
`;

const plain = { 'Content-Type': 'text/plain; charset=utf-8', 'Cache-Control': 'no-store', 'Pragma': 'no-cache' };
const html = { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store', 'Pragma': 'no-cache' };

let handled = 0;
let failed = false;
let closing = false;

const finish = (res, status, headers) => {
  if (res.writableEnded) return;
  res.writeHead(status, headers);
  res.end();
};

let server = null;

const shutdown = (code) => {
  if (closing) return;
  closing = true;
  // Finish in-flight responses, drop idle keep-alive sockets, and never hang:
  // the fallback exit is the only bound on an unresponsive peer.
  server.close(() => process.exit(failed ? 1 : code));
  server.closeIdleConnections();
  setTimeout(() => process.exit(1), 5_000).unref();
};

server = http.createServer((req, res) => {
  // An unroutable request must not be answered as a page or counted as an ack.
  let route = null;
  try {
    route = new URL(req.url, 'http://127.0.0.1').pathname;
  } catch {
    finish(res, 400, plain);
    req.resume();
    return;
  }

  // Stop stays reachable after the request budget is spent so teardown is
  // orderly rather than a kill.
  if (route === '/stop' && req.method === 'POST') {
    req.resume();
    res.on('finish', () => shutdown(failed ? 1 : 0));
    res.on('close', () => shutdown(failed ? 1 : 0));
    finish(res, 200, plain);
    return;
  }

  if (closing) {
    finish(res, 503, plain);
    req.resume();
    return;
  }

  handled += 1;
  if (handled > MAX_REQUESTS) {
    finish(res, 503, plain);
    req.resume();
    return;
  }

  try {
    const match = /^\/(page|ack)\/(\d)\/(\d)$/.exec(route);
    const launch = match ? Number(match[2]) : -1;
    const index = match ? Number(match[3]) : -1;
    if (!match || launch >= LAUNCHES || index >= PAGES) {
      finish(res, 404, plain);
      req.resume();
      return;
    }
    if (match[1] === 'page') {
      if (req.method !== 'GET') {
        finish(res, 405, plain);
        req.resume();
        return;
      }
      res.writeHead(200, html);
      res.end(page(launch, index));
      req.resume();
      return;
    }
    if (req.method !== 'POST') {
      finish(res, 405, plain);
      req.resume();
      return;
    }
    // Drain the (empty) body, then record the ack before answering, so a
    // returned 204 always means the digit is on disk.
    req.resume();
    req.on('end', () => {
      try {
        fs.appendFileSync(path.join(root, 'acks-' + launch + '.txt'), index + '\n');
        finish(res, 204, plain);
      } catch {
        // A lost ack must fail the arm and never vanish: no output, exit nonzero.
        failed = true;
        finish(res, 500, plain);
      }
    });
  } catch {
    failed = true;
    finish(res, 500, plain);
    req.resume();
  }
});

// Static tokens only: a raw exception message can carry a path.
server.on('error', () => {
  process.stderr.write('ram-pages: listen failed\n');
  process.exit(70);
});

server.listen(0, '127.0.0.1', () => {
  try {
    const port = String(server.address().port);
    fs.writeFileSync(path.join(root, 'port.tmp'), port, 'utf8');
    fs.renameSync(path.join(root, 'port.tmp'), path.join(root, 'port.txt'));
  } catch {
    process.stderr.write('ram-pages: port file failed\n');
    process.exit(70);
  }
});

process.on('SIGTERM', () => shutdown(1));
process.on('uncaughtException', () => {
  process.stderr.write('ram-pages: unexpected failure\n');
  process.exit(70);
});
process.on('unhandledRejection', () => {
  process.stderr.write('ram-pages: unexpected failure\n');
  process.exit(70);
});
