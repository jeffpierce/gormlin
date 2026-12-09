// Fixture pages for the page canvas witness (nocdp-canvas.mjs). Loopback only.
// Each page carries a fixed-position marker block whose colour names the page,
// so a captured frame says which document is on screen.
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';

export const KINDS = {
  'dark-scheme': { css: ':root{color-scheme:dark}', marker: '#b000b0' },
  'light-scheme': { css: ':root{color-scheme:light}', marker: '#00a0a0' },
  'dark-bg': { css: 'html,body{background:#15181c;color:#dddddd}', marker: '#b06000' },
  'light-bg': { css: 'html,body{background:#fafafa;color:#222222}', marker: '#3050c0' },
  'empty': { css: '', marker: '' },
};
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=', 'base64');

function page({ title, kind, head = '', body = '', slow = 0 }) {
  const k = KINDS[kind];
  if (kind === 'empty') return '<!doctype html><html><head><title>' + title + '</title>' + head + '</head><body></body></html>';
  return '<!doctype html><html><head><meta charset=utf-8><title>' + title + '</title>' + head +
    '<style>' + k.css + ' body{font:22px sans-serif;margin:0;padding:90px 40px}' +
    ' #m{position:fixed;left:0;top:0;width:260px;height:60px;background:' + k.marker + '}</style></head>' +
    '<body><div id=m></div><h1>' + title + '</h1><p>Witness text on a ' + kind + ' page.</p>' + body +
    (slow ? '<img alt="" width=1 height=1 src="/slow.png?ms=' + slow + '&n=' + Math.random() + '">' : '') +
    '</body></html>';
}

// The page reports its own global names; `extra` is page JS evaluated at report time.
const reporter = (label, extra = '{}') => '<script>(()=>{const head=Object.getOwnPropertyNames(window);' +
  'const look=n=>/gormlin|canvas.?probe|page.?canvas|__cef|cefquery|native_?post/i.test(n);' +
  'addEventListener("load",()=>setTimeout(()=>{const late=Object.getOwnPropertyNames(window);' +
  'let extra;try{extra=(' + extra + ')}catch(e){extra={error:String(e)}}' +
  'fetch("/report",{method:"POST",body:JSON.stringify({case:"' + label + '",href:location.href,' +
  'head_count:head.length,late_count:late.length,head,late,flagged_head:head.filter(look),flagged_late:late.filter(look),' +
  'symbols:Object.getOwnPropertySymbols(window).map(String),typeof_report:typeof window.__gormlin_page_canvas_report,' +
  'globalThis_same:Object.getOwnPropertyNames(globalThis).length===late.length,extra})});},3000));})();</script>';

const OVERRIDES = {
  // Real scheme dark; the page's own getComputedStyle and matchMedia claim light.
  'override-dark': { kind: 'dark-scheme', expect: 'web_dark', script: 'const fake={colorScheme:"light",backgroundColor:"rgb(255, 255, 255)"};' +
    'window.getComputedStyle=function(){return fake};window.matchMedia=function(q){return{matches:false,media:q}};' },
  // Real scheme light; the overrides claim dark.
  'override-light': { kind: 'light-scheme', expect: 'web_light', script: 'const fake={colorScheme:"dark",backgroundColor:"rgb(0, 0, 0)"};' +
    'window.getComputedStyle=function(){return fake};window.matchMedia=function(q){return{matches:true,media:q}};' },
  // "light dark": the answer comes from prefers-color-scheme, which the page inverts.
  'override-mm': { kind: 'light-scheme', css: ':root{color-scheme:light dark !important}', expect: 'real_prefers', script:
    'window.__real=matchMedia("(prefers-color-scheme: dark)").matches;' +
    'window.matchMedia=function(q){return{matches:!window.__real,media:q}};' },
  // Beyond the brief: the prototype getter the probe reads through, not the window function.
  'proto-dark': { kind: 'dark-scheme', expect: 'web_dark', script: 'window.__desc=!!Object.getOwnPropertyDescriptor(CSSStyleDeclaration.prototype,"colorScheme");' +
    'Object.defineProperty(CSSStyleDeclaration.prototype,"colorScheme",{get(){return "light"},configurable:true});' },
  // Beyond the brief: a page that makes the probe throw a page-chosen message.
  'throw-dark': { kind: 'dark-scheme', expect: 'web_dark', script: 'PerformanceObserverEntryList.prototype.getEntriesByName=function(){throw new Error("PAGE-CHOSEN-TEXT-4242")};' +
    'const o=Document.prototype;Object.defineProperty(o,"readyState",{get(){throw new Error("PAGE-CHOSEN-READYSTATE-4242")},configurable:true});' },
};

export function startCanvasFixtures(out) {
  const append = (name, row) => fs.appendFileSync(path.join(out, name + '.jsonl'),
    JSON.stringify({ time: new Date().toISOString(), ...row }) + '\n');
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, 'http://fixture');
    const q = Object.fromEntries(url.searchParams);
    append('fixture', { url: req.url, method: req.method });
    const html = text => { res.writeHead(200, { 'Content-Type': 'text/html', 'Cache-Control': 'no-store' }); res.end(text); };
    const later = (ms, fn) => { const t = setTimeout(fn, Number(ms) || 0); res.on('close', () => clearTimeout(t)); };
    if (url.pathname === '/report' && req.method === 'POST') {
      const chunks = [];
      req.on('data', c => chunks.push(c));
      req.on('end', () => { try { append('page-reports', JSON.parse(Buffer.concat(chunks).toString('utf8'))); } catch (e) { append('page-reports', { error: String(e) }); } res.end('ok'); });
      return;
    }
    if (url.pathname === '/slow.png') return later(q.ms, () => { res.writeHead(200, { 'Content-Type': 'image/png', 'Cache-Control': 'no-store' }); res.end(PNG); });
    if (url.pathname === '/slow.css') return later(q.ms, () => { res.writeHead(200, { 'Content-Type': 'text/css', 'Cache-Control': 'no-store' }); res.end('p{margin:20px}'); });
    if (url.pathname === '/hang' || url.pathname === '/hang.css') { res.writeHead(200, { 'Content-Type': url.pathname.endsWith('css') ? 'text/css' : 'image/png' }); return; }
    let m = /^\/c1\/([a-z-]+)$/.exec(url.pathname);
    // css=N: a render-blocking stylesheet answered after N ms, so the new document commits and paints nothing meanwhile.
    if (m && KINDS[m[1]]) return html(page({ title: 'C1 ' + m[1] + ' slow=' + (q.slow || 0) + ' css=' + (q.css || 0), kind: m[1],
      slow: Number(q.slow) || 0, head: Number(q.css) ? '<link rel=stylesheet href="/slow.css?ms=' + Number(q.css) + '">' : '' }));
    if (url.pathname === '/c2/noload') return html(page({ title: 'C2 noload', kind: 'dark-scheme', body: '<img alt="" width=1 height=1 src="/hang">' }));
    // Loads and paints, then holds the renderer's main thread for ms after the load event: a probe sent at load end waits.
    if (url.pathname === '/c2/busy' || url.pathname === '/c5/busy') return html(page({ title: 'busy ' + (Number(q.ms) || 5000), kind: 'dark-scheme',
      slow: Number(q.slow) || 0,
            // performance.now, not Date.now: the WSL wall clock steps by seconds during runs and would cut the loop short.
      head: '<script>addEventListener("load",()=>setTimeout(()=>{const e=performance.now()+' + (Number(q.ms) || 5000) + ';while(performance.now()<e);},0));</script>' }));
    if (url.pathname === '/c2/nopaint') return html(page({ title: 'C2 nopaint', kind: 'dark-scheme', head: '<link rel=stylesheet href="/hang.css">' }));
    if (url.pathname === '/c3/globals') return html(page({ title: 'C3 globals', kind: 'light-bg', head: reporter('globals') }));
    m = /^\/c3\/([a-z-]+)$/.exec(url.pathname);
    if (m && OVERRIDES[m[1]]) {
      const o = OVERRIDES[m[1]];
      const head = '<script>' + o.script + '</script>' + (o.css ? '<style>' + o.css + '</style>' : '') +
        reporter(m[1], '{expect:"' + o.expect + '",real_prefers_dark:window.__real,proto_accessor:window.__desc}');
      return html(page({ title: 'C3 ' + m[1], kind: o.kind, head }));
    }
    if (url.pathname === '/c4/step') {
      const i = Number(q.i) || 0;
      const next = '/c4/step?i=' + (i + 1) + '&run=' + (q.run || 1);
      if (i >= 10) return html(page({ title: 'C4 final i=10', kind: 'dark-scheme' }));
      const delays = [0, 0, 5, 10, 20];
      const script = i % 2
        ? '<script>document.addEventListener("DOMContentLoaded",()=>setTimeout(()=>location.href="' + next + '",30));</script>'
        : '<script>addEventListener("load",()=>setTimeout(()=>location.href="' + next + '",' + delays[i / 2] + '));</script>';
      return html(page({ title: 'C4 step i=' + i, kind: i % 2 ? 'light-scheme' : 'dark-scheme', head: script, slow: i % 2 ? 800 : 100 }));
    }
    if (url.pathname === '/c5/nopaint') return html(page({ title: 'C5 nopaint', kind: 'dark-scheme', head: '<link rel=stylesheet href="/slow.css?ms=' + (Number(q.css) || 15000) + '">' }));
    if (url.pathname === '/c5/empty') return html(page({ title: 'C5 empty', kind: 'empty' }));
    res.writeHead(404);
    res.end();
  });
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => resolve(server));
  });
}
