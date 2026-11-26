import { createServer } from 'node:http';

const opener = String.raw`<!doctype html>
<meta charset="utf-8">
<title>Popup witness opener</title>
<h1>Popup witness opener</h1>
<button type="button" data-mode="auto">Open popup that closes</button>
<button type="button" data-mode="manual">Open popup for the tab close button</button>
<button type="button" id="refuse">Open an external application link</button>
<button type="button" id="liveness">Check opener liveness</button>
<pre id="messages" aria-live="polite"></pre>
<pre id="branding"></pre>
<script>
  const messages = document.querySelector('#messages');
  let active, count = 0;
  for (const button of document.querySelectorAll('[data-mode]')) {
    button.onclick = () => {
      active = window.open('/popup?mode=' + button.dataset.mode, '_blank', 'popup,width=640,height=440');
      messages.textContent += active ? 'Popup returned a WindowProxy\n' : 'Popup returned null\n';
    };
  }
  document.querySelector('#refuse').onclick = () => {
    window.open('mailto:popup-witness@example.invalid', '_blank', 'popup');
  };
  document.querySelector('#liveness').onclick = () => {
    messages.textContent += 'Opener click ' + ++count + '\n';
  };
  window.addEventListener('message', event => {
    if (event.origin === location.origin && event.source === active &&
        (event.data === 'popup ready' || event.data === 'popup calling window.close')) {
      messages.textContent += event.data + '\n';
    }
  });
  fetch('/headers').then(response => response.json()).then(headers => {
    document.querySelector('#branding').textContent = JSON.stringify({
      jsUserAgent: navigator.userAgent,
      jsBrands: navigator.userAgentData?.brands,
      ...headers,
    }, null, 2);
  });
</script>`;

const popup = String.raw`<!doctype html>
<meta charset="utf-8">
<title>Popup witness child</title>
<h1>Popup witness child</h1>
<p id="opener"></p>
<button type="button" id="bounds">Try to move and resize the popup</button>
<button type="button" id="close">Call window.close()</button>
<script>
  const inform = message => window.opener?.postMessage(message, location.origin);
  const close = () => {
    inform('popup calling window.close');
    window.close();
  };
  document.querySelector('#opener').textContent = window.opener ? 'Opener available' : 'Opener missing';
  document.querySelector('#bounds').onclick = () => {
    window.moveTo(0, 0);
    window.resizeTo(screen.availWidth, screen.availHeight);
  };
  document.querySelector('#close').onclick = close;
  inform('popup ready');
  if (new URLSearchParams(location.search).get('mode') === 'auto') setTimeout(close, 3000);
</script>`;

const extensionTarget = String.raw`<!doctype html>
<meta charset="utf-8">
<title>Extension creation witness</title>
<h1 id="api"></h1>
<pre id="identity"></pre>
<pre id="branding"></pre>
<script>
  const api = new URLSearchParams(location.search).get('api');
  const documentId = crypto.randomUUID();
  document.title = 'Extension witness: chrome.' + api + '.create';
  document.querySelector('#api').textContent = document.title;
  const showIdentity = () => {
    document.querySelector('#identity').textContent = JSON.stringify({ documentId, url: location.href }, null, 2);
  };
  window.addEventListener('hashchange', showIdentity);
  showIdentity();
  fetch('/headers').then(response => response.json()).then(headers => {
    document.querySelector('#branding').textContent = JSON.stringify({
      jsUserAgent: navigator.userAgent,
      jsBrands: navigator.userAgentData?.brands,
      ...headers,
    }, null, 2);
  });
</script>`;

const server = createServer((req, res) => {
  const pathname = new URL(req.url, 'http://localhost').pathname;
  res.setHeader('Cache-Control', 'no-store');
  if (pathname === '/headers') {
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ userAgent: req.headers['user-agent'], secChUa: req.headers['sec-ch-ua'] }));
    return;
  }
  const page = { '/': opener, '/popup': popup, '/extension': extensionTarget }[pathname];
  if (page === undefined) {
    res.writeHead(404).end();
    return;
  }
  res.setHeader('Content-Type', 'text/html; charset=utf-8');
  res.end(page);
});

server.listen(0, '127.0.0.1', () => {
  console.log('http://127.0.0.1:' + server.address().port + '/');
});
