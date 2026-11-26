import { createServer } from 'node:http';

const sibling = `<!doctype html>
<meta charset="utf-8"><meta name="color-scheme" content="dark"><style>:root{color-scheme:dark}html,body{background:#121212;color:#e6e6e6;font-family:system-ui,sans-serif}button,input{background:#262626;color:#e6e6e6;border:1px solid #444;border-radius:4px;padding:4px 8px}a{color:#8ab4f8}pre{background:#1b1b1b;padding:8px}</style>
<title>Extension witness sibling</title>
<h1>Extension witness sibling</h1>
<button type="button" id="load">Start delayed request</button>
<button type="button" id="click">Check sibling input</button>
<p id="load-state" aria-live="polite"></p>
<p id="click-count" aria-live="polite"></p>
<script>
const load = document.querySelector('#load');
const loadState = document.querySelector('#load-state');
load.onclick = async () => {
  load.disabled = true;
  loadState.textContent = 'Request pending';
  try {
    const response = await fetch('/slow');
    if (!response.ok) throw new Error('HTTP ' + response.status);
    loadState.textContent = await response.text();
  } catch (error) {
    loadState.textContent = 'Request failed: ' + error.message;
  } finally {
    load.disabled = false;
  }
};
let clicks = 0;
document.querySelector('#click').onclick = () => {
  document.querySelector('#click-count').textContent = 'Sibling clicks: ' + ++clicks;
};
</script>`;

const target = `<!doctype html>
<meta charset="utf-8"><meta name="color-scheme" content="dark"><style>:root{color-scheme:dark}html,body{background:#121212;color:#e6e6e6;font-family:system-ui,sans-serif}button,input{background:#262626;color:#e6e6e6;border:1px solid #444;border-radius:4px;padding:4px 8px}a{color:#8ab4f8}pre{background:#1b1b1b;padding:8px}</style>
<title>Extension creation witness target</title>
<h1 id="api"></h1>
<p id="url"></p>
<button type="button" id="save-cookie">Set witness cookie</button>
<p id="cookie" aria-live="polite"></p>
<script>
const api = new URLSearchParams(location.search).get('api');
document.title = 'Extension witness — ' + api;
document.querySelector('#api').textContent = document.title;
document.querySelector('#url').textContent = location.href;
const showCookie = () => {
  const hasCookie = document.cookie.split('; ').includes('extension_witness=present');
  document.querySelector('#cookie').textContent = hasCookie ? 'Witness cookie present' : 'Witness cookie absent';
};
document.querySelector('#save-cookie').onclick = () => {
  document.cookie = 'extension_witness=present; Path=/; SameSite=Lax';
  showCookie();
};
showCookie();
</script>`;

const server = createServer((req, res) => {
  const { pathname } = new URL(req.url, 'http://127.0.0.1');
  res.setHeader('Cache-Control', 'no-store');
  if (pathname === '/slow') {
    console.log('Sibling request started at ' + new Date().toISOString());
    res.setHeader('Content-Type', 'text/plain; charset=utf-8');
    const timer = setTimeout(() => {
      console.log('Sibling request completed at ' + new Date().toISOString());
      res.end('Request completed');
    }, 8000);
    res.on('close', () => clearTimeout(timer));
    return;
  }
  const page = { '/': sibling, '/extension': target }[pathname];
  if (typeof page !== 'string') {
    res.writeHead(404).end();
    return;
  }
  res.setHeader('Content-Type', 'text/html; charset=utf-8');
  res.end(page);
});

server.listen(Number(process.env.FIXTURE_PORT) || 0, '127.0.0.1', () => {
  console.log('http://127.0.0.1:' + server.address().port + '/');
});
