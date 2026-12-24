// The small site and the local pages tools/witness/browser-batch.mjs drives: every page is served on loopback, and
// what a page did is known from the requests it sent, not from what the tool said.
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import zlib from 'node:zlib';

export const ROWS = [1, 2, 3, 4, 5];
const page = (title, body) => '<!doctype html><html><head><title>' + title + '</title></head><body>' + body + '</body></html>';
const form = page('Witness form', '<h1>Form page</h1>' + ROWS.map(n => `<p><input id="t${n}"> <select id="s${n}"><option value="">choose</option>
  <option value="red">Red</option><option value="blue">Blue</option></select> <input type="checkbox" id="c${n}"
  onchange="navigator.sendBeacon('/event?c${n}=' + this.checked)"></p>`).join('') + `<button id="save" type="button">Save</button><div id="out"></div>
  <script>document.getElementById('save').onclick = async () => {
    const v = (id) => document.getElementById(id);
    const rows = [${ROWS}].map(n => ({ text: v('t' + n).value, choice: v('s' + n).value, checked: v('c' + n).checked }));
    const said = await (await fetch('/save', { method: 'POST', body: JSON.stringify(rows) })).text();
    v('out').innerHTML = '<p id="saved"></p>'; v('saved').textContent = said;
  };</script>`);
const late = page('Witness late', `<h1>Late page</h1><button id="start" onclick="setTimeout(() => { const b = document.createElement('button');
  b.id = 'late'; b.textContent = 'Late button'; b.onclick = () => navigator.sendBeacon('/event?late=clicked'); document.body.append(b); }, 2000)">Start</button>`);
const tall = page('Witness tall', '<h1>Tall page</h1><div style="height:300px;background:#c0f">violet block</div><div style="height:4000px"></div><p>bottom</p>');
const dialog = page('Witness dialog', `<h1>Dialog page</h1><button id="ask" onclick="navigator.sendBeacon('/event?confirm=' + confirm('Witness question?'))">Ask me</button>`);

// Serves until close(). events holds every beacon in order, saves the posted forms, marks where a marker script ran.
export async function startSite() {
  const site = { events: [], saves: [], marks: [], visits: [] };
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://x');
    let body = '';
    for await (const chunk of req) body += chunk;
    const html = (text) => { res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' }); res.end(text); };
    const q = Object.fromEntries(url.searchParams);
    if (url.pathname === '/form') return html(form);
    if (url.pathname === '/late') return html(late);
    if (url.pathname === '/tall') return html(tall);
    if (url.pathname === '/dialog') return html(dialog);
    if (url.pathname === '/first') return html(page('Witness first', `<h1>First page ${q.round}</h1><a id="next" href="/second?round=${q.round}&delay=${q.delay}">Next</a>`));
    if (url.pathname === '/second') {
      site.visits.push(q.round);
      if (Number(q.delay)) await new Promise(r => setTimeout(r, Number(q.delay)));
      return html(page('Witness second', `<h1>Second page ${q.round}</h1>`));
    }
    if (url.pathname === '/save') { site.saves.push(JSON.parse(body)); return res.end('Saved ' + JSON.parse(body).length + ' rows'); }
    if (url.pathname === '/event') site.events.push(url.search.slice(1));
    if (url.pathname === '/mark') site.marks.push(q);
    res.writeHead(204);
    res.end();
  });
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  return Object.assign(site, { url: (p) => 'http://127.0.0.1:' + server.address().port + p, close() { server.close(); server.closeAllConnections(); } });
}

// A 60 by 60 PNG of one colour.
function png(r, g, b) {
  const chunk = (type, data) => {
    const named = Buffer.concat([Buffer.from(type), data]);
    const out = Buffer.alloc(data.length + 12);
    out.writeUInt32BE(data.length, 0); named.copy(out, 4); out.writeUInt32BE(zlib.crc32(named), data.length + 8);
    return out;
  };
  const head = Buffer.alloc(13);
  head.writeUInt32BE(60, 0); head.writeUInt32BE(60, 4); head[8] = 8; head[9] = 2;
  const row = Buffer.concat([Buffer.from([0]), Buffer.concat(Array(60).fill(Buffer.from([r, g, b])))]);
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', head), chunk('IDAT', zlib.deflateSync(Buffer.concat(Array(60).fill(row)))), chunk('IEND', Buffer.alloc(0))]);
}

export const SECRET = { page: 'DENIEDPAGE-7391', frame: 'DENIEDFRAME-7392', ask: 'ASKPAGE-7393', askNo: 'ASKNO-7394', file: 'DENIEDFILE-7395' };
// The project's local pages: open/page.html loads one picture and one frame from its own folder and one of each from
// denied/. Each frame tells the page its text, so a frame that loads shows in what read_page returns.
export function writeProject(project) {
  const put = (name, data) => { fs.mkdirSync(path.dirname(path.join(project, name)), { recursive: true }); fs.writeFileSync(path.join(project, name), data); };
  const frame = (text) => `<p>${text}</p><script>parent.postMessage('${text}', '*')</script>`;
  put('open/page.html', page('Open page', `<h1>Open page</h1><script>onmessage = (e) => { const p = document.createElement('p'); p.textContent = 'a frame says ' + e.data; document.body.append(p); };</script><img id="ok" src="ok.png"><img id="no" src="../denied/no.png">
    <iframe src="ok-frame.html" width="400" height="80"></iframe><iframe src="../denied/frame.html" width="400" height="80"></iframe>`));
  put('open/ok-frame.html', page('ok frame', frame('OPENFRAME-551')));
  put('open/ok.png', png(0, 180, 0));
  put('open/new.txt', 'as committed\n');
  put('denied/no.png', png(220, 0, 0));
  put('denied/frame.html', page('denied frame', frame(SECRET.frame)));
  put('denied/page.html', page('Denied title', '<h1>' + SECRET.page + '</h1>'));
  put('denied/x.txt', 'as committed\n');
  put('ask/yes.html', page('Ask yes', '<h1>' + SECRET.ask + '</h1>'));
  put('ask/no.html', page('Ask no', '<h1>' + SECRET.askNo + '</h1>'));
}
