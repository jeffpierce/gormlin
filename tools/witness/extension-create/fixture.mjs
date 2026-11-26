import { createServer } from 'node:http';

const dark = `<meta charset="utf-8"><meta name="color-scheme" content="dark"><style>:root{color-scheme:dark}html,body{background:#121212;color:#e6e6e6;font-family:system-ui,sans-serif}button,input{background:#262626;color:#e6e6e6;border:1px solid #444;border-radius:4px;padding:4px 8px}a{color:#8ab4f8}pre{background:#1b1b1b;padding:8px}</style>`;

const sibling = `<!doctype html>
${dark}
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
${dark}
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

const showPopupCookie = `
function showPopupCookie() {
  const present = document.cookie.split('; ').includes('private_popup_witness=present');
  document.querySelector('#cookie').textContent = present ? 'Popup witness cookie present' : 'Popup witness cookie absent';
}
showPopupCookie();`;

const privatePopup = `<!doctype html>
${dark}
<title>Private popup witness</title>
<h1>Private popup witness</h1>
<button type="button" id="save-popup-cookie">Set popup witness cookie</button>
<p id="cookie" aria-live="polite"></p>
<button type="button" id="open-popup">Open popup</button>
<button type="button" id="post-and-close">Popup posts back and closes</button>
<p id="open-result" aria-live="polite"></p>
<p id="messages" aria-live="polite">Popup messages received 0</p>
<script>
${showPopupCookie}
document.querySelector('#save-popup-cookie').onclick = () => {
  document.cookie = 'private_popup_witness=present; Path=/; SameSite=Lax';
  showPopupCookie();
};
function openPopup(path) {
  const popup = window.open(path, '_blank', 'popup');
  document.querySelector('#open-result').textContent = popup ? 'window.open returned a popup reference' : 'window.open returned null';
}
document.querySelector('#open-popup').onclick = () => openPopup('/popup');
document.querySelector('#post-and-close').onclick = () => openPopup('/popup?post-and-close');
let messages = 0;
window.addEventListener('message', event => {
  if (event.origin !== location.origin || event.data !== 'private-popup-witness') return;
  document.querySelector('#messages').textContent = 'Popup messages received ' + ++messages;
});
</script>`;

const popup = `<!doctype html>
${dark}
<title>Popup witness target</title>
<h1>Popup witness target</h1>
<p id="cookie"></p>
<p id="opener"></p>
<script>
${showPopupCookie}
document.querySelector('#opener').textContent = window.opener ? 'Opener available' : 'Opener absent';
if (new URLSearchParams(location.search).has('post-and-close') && window.opener) {
  window.opener.postMessage('private-popup-witness', location.origin);
  window.close();
}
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
  const page = { '/': sibling, '/extension': target, '/private-popup': privatePopup, '/popup': popup }[pathname];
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
