# Find in page, used with real keys and clicks in the app's own window (or in Google Chrome): look.py <gormlin exe | chrome> <out dir>
# The pages report what they show (scroll place, every hit's box and whether it is in the visible part); the app's own log has the counts.
import json, os, shutil, tempfile, subprocess as sp, sys, threading, time, urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import pyautogui as ui
app, out = sys.argv[1:3]
only = sys.argv[3].split(',') if len(sys.argv) > 3 else None
chrome = app == 'chrome'
win, mac = sys.platform == 'win32', sys.platform == 'darwin'
os.makedirs(out, exist_ok=True)
ui.FAILSAFE = False
ui.PAUSE = 0.02
PORT = 8306
state, cmd = {}, {'n': 0}
STYLE = '<!doctype html><meta charset=utf-8><title>%s</title><style>body{background:#14161b;color:#d6d9e0;font:16px/24px sans-serif;margin:0}p{margin:0;padding:0 16px}iframe{border:1px solid #555;width:90%%;height:200px;margin:16px}</style>'
REPORT = '''<script>
const frames = [];
function hits() { const r = []; const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); let n;
  while ((n = w.nextNode())) { if (n.parentElement.closest('script,style')) continue; for (const m of n.data.matchAll(/heron/gi)) { const g = document.createRange(); g.setStart(n, m.index); g.setEnd(n, m.index + 5); const b = g.getBoundingClientRect();
    let top = 0, bottom = innerHeight; for (let e = n.parentElement; e; e = e.parentElement) if (e.scrollHeight > e.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(e).overflowY)) { const q = e.getBoundingClientRect(); top = Math.max(top, q.top); bottom = Math.min(bottom, q.bottom); }
    r.push([m[0], Math.round(b.left), Math.round(b.top), b.height > 0 && b.top >= top && b.bottom <= bottom]); } } return r; }
setInterval(() => { const box = document.getElementById('box');
  fetch('/state', { method: 'POST', body: JSON.stringify({ at: location.pathname + location.search, y: Math.round(scrollY), box: box && Math.round(box.scrollTop), h: innerHeight, sel: String(getSelection()).slice(0, 40), hits: hits() }) }).catch(() => {}); }, 150);
</script>'''
def lines(n, words, first=''):
    return first + ''.join(f'<p>Line {i}. {words.get(i, "Plain words that stand here to fill the page.")}</p>' for i in range(1, n + 1))
WORDS = {120: 'A heron stands here.', 300: 'They said the heron by the lake was grey.', 301: 'Next to it.', 480: 'A Heron and a HERON.', 700: 'The last heron.'}
VIRTUAL = '''<style>html,body{height:100%;overflow:hidden}#box{height:100vh;overflow:auto;position:relative}#all{position:relative}#all div{position:absolute;left:16px;height:60px}</style><div id=box><div id=all></div></div><script>
const N = 500, H = 60, box = document.getElementById('box'), all = document.getElementById('all'); all.style.height = N * H + 'px';
const text = (i) => 'Row ' + i + (i % 100 === 7 ? '. A heron that is far away.' : i > N - 14 && i % 4 === 0 ? '. A heron near the end.' : '. Plain words in this row.');
function draw() { const a = Math.max(0, Math.floor(box.scrollTop / H) - 12), b = Math.min(N, a + Math.ceil(box.clientHeight / H) + 24); all.replaceChildren(...Array.from({ length: b - a }, (_, k) => { const d = document.createElement('div'); d.style.top = (a + k) * H + 'px'; d.textContent = text(a + k); return d; })); }
box.onscroll = draw; box.scrollTop = 1e9; draw();</script>'''
ROWS = '''<style>html, body { height: 100%; overflow: hidden } #box { height: 100vh; overflow: auto } #all { position: relative } .row { position: absolute; left: 0; right: 0; padding: 10px 16px; box-sizing: border-box }</style><div id=box><div id=all></div></div><script>
  const N = 400, box = document.getElementById('box'), all = document.getElementById('all'), high = Array(N).fill(90);
  const text = (i) => 'Row ' + i + '. ' + (i === 12 ? 'Here an osprey, not a heron, stands. ' : '') + 'Words that fill the row. '.repeat(1 + (i * 7) % 23);
  let wanted = false;
  const draw = () => { wanted = false;
    for (let round = 0; round < 4; round++) {
      let top = 0, first = 0; while (first < N - 1 && top + high[first] < box.scrollTop - 300) top += high[first++];
      all.textContent = ''; let y = top, i = first; const rows = [];
      for (; i < N && y < box.scrollTop + box.clientHeight + 300; i++) { const d = document.createElement('div'); d.className = 'row'; d.style.top = y + 'px'; d.innerHTML = text(i); all.append(d); rows.push([i, d]); y += high[i]; }
      let same = true; for (const [k, d] of rows) if (d.offsetHeight !== high[k]) { high[k] = d.offsetHeight; same = false; }
      all.style.height = high.reduce((a, b) => a + b, 0) + 'px';
      if (same) break;
    } };
  box.onscroll = () => { if (!wanted) { wanted = true; requestAnimationFrame(draw); } };
  draw(); for (let k = 0; k < 5; k++) { box.scrollTop = 1e9; draw(); }</script>'''
def page(path):
    if path == '/rows': return STYLE % 'rows' + ROWS + REPORT
    if path == '/long': return STYLE % 'long' + lines(900, WORDS) + REPORT
    if path == '/box': return STYLE % 'box' + '<style>body{height:100vh;overflow:hidden}</style><div id=box style="height:100vh;overflow:auto">' + lines(900, WORDS) + '</div>' + REPORT
    if path == '/virtual': return STYLE % 'virtual' + VIRTUAL + REPORT
    if path == '/frame': return STYLE % 'frame' + lines(60, {30: 'A heron in the page.'}) + '<iframe src="/inner"></iframe>' + lines(60, {}) + f'<iframe src="http://localhost:{PORT}/other"></iframe>' + lines(40, {}) + REPORT
    if path in ('/inner', '/other'): return STYLE % path[1:] + lines(80, {50: f'A heron in the frame {path[1:]}.'}) + REPORT
    if path == '/late': return STYLE % 'late' + lines(200, {40: 'A heron from the start.'}) + '<div id=more></div>' + REPORT + "<script>setInterval(async () => { const n = Number(await (await fetch('/cmd')).text()); const m = document.getElementById('more'); while (m.children.length < n) { const p = document.createElement('p'); p.textContent = 'A heron that came later, number ' + (m.children.length + 1); m.append(p); } }, 200);</script>"
    if path == '/corner': return STYLE % 'corner' + '<div style="display:flex;justify-content:flex-end;padding:18px 60px">A heron in the corner</div><p>Another heron on the left</p>' + lines(300, {150: 'A far heron.'}) + REPORT
    if path == '/own': return STYLE % 'own' + '<h2 id=own>The page has a find of its own</h2>' + lines(100, {60: 'A heron.'}) + "<script>addEventListener('keydown', (e) => { if ((e.ctrlKey || e.metaKey) && e.key === 'f') { e.preventDefault(); document.getElementById('own').textContent = 'THE PAGE OPENED ITS OWN FIND'; } });</script>" + REPORT
    return STYLE % 'none' + 'nothing'
class Site(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def say(self, body, kind='text/html; charset=utf-8'):
        b = body.encode(); self.send_response(200); self.send_header('Content-Type', kind); self.send_header('Content-Length', str(len(b))); self.send_header('Cache-Control', 'no-store'); self.end_headers(); self.wfile.write(b)
    def do_GET(self): self.say(str(cmd['n']) if self.path == '/cmd' else page(self.path.split('?')[0]))
    def do_POST(self):
        s = json.loads(self.rfile.read(int(self.headers['Content-Length']))); state[s['at']] = s; self.say('')
threading.Thread(target=ThreadingHTTPServer(('127.0.0.1', PORT), Site).serve_forever, daemon=True).start()

data = tempfile.mkdtemp(prefix='find-data-')
LOG = os.path.join(data, 'logs', 'gormlin.log.jsonl')
said = open(os.path.join(out, 'look.txt'), 'w', encoding='utf8')
def say(*a):
    s = ' '.join(str(x) for x in a); print(s, flush=True); said.write(s + '\n'); said.flush()
seen = 0
def counts():
    global seen
    if chrome or not os.path.exists(LOG): return ''
    b = open(LOG, 'rb').read(); new, seen = b[seen:], len(b)
    r = []
    for l in new.decode('utf8', 'replace').split('\n'):
        try: d = json.loads(l)
        except ValueError: continue
        if d.get('msg') == 'browser find through unloaded rows': r.append(f"ROWS {d['outcome']} {d['steps']} steps {d['elapsed_ms']} ms")
        elif d.get('msg') == 'browser find result': r.append(f"#{d['search']} {d['active']}/{d['count']}{'' if d['final'] else ' partial'}" + (f" rect {d['rect']}" if 'rect' in d else ''))
        elif str(d.get('msg', '')).startswith('browser find'): r.append(d['msg'][13:] + (f"(len {d.get('query_len')} fwd {d.get('forward')} next {d.get('next')})" if 'query_len' in d else ''))
    return ' | '.join(r)
n = 0
def shot(name, wait=1.0):
    global n
    time.sleep(wait); n += 1
    f = f'{n:02d}-{name}.png'; sp.run(['screencapture', '-x', os.path.join(out, f)], check=True) if mac else ui.screenshot(os.path.join(out, f))
    say(f'\n{f}'); say('  app:', counts())
    for at in WATCH:
        s = state.get(at)
        if s: say(f"  {at}: y={s['y']} box={s['box']} h={s['h']} sel={s['sel']!r} visible={[h for h in s['hits'] if h[3]]} of {len(s['hits'])}")
MOD = 'command' if mac else 'ctrl'
def chord(*k): ui.hotkey(*k, interval=0.05); time.sleep(0.3)
def go(path, wait=2.5):
    global WATCH
    global opened; opened += 1; path += f'?{opened}'
    WATCH = [path] + (['/inner', '/other'] if path.startswith('/frame') else [])
    state.clear(); url = f'http://127.0.0.1:{PORT}{path}'
    if chrome: chord('ctrl', 'l'); ui.write(url, interval=0.01); ui.press('enter')
    else: sp.Popen([app, '--data-root', data, url], stdout=sp.DEVNULL, stderr=sp.DEVNULL)
    end = time.time() + 30
    while path not in state and time.time() < end: time.sleep(0.2)
    if path not in state: say('NOT OPEN', path)
    time.sleep(wait)
def find(text, pace): chord(MOD, 'f'); time.sleep(0.5); ui.write(text, interval=pace)
WATCH = []; opened = 0
if not win and not mac: sp.Popen(['openbox']); time.sleep(1)
os.makedirs(data, exist_ok=True)
if chrome: sp.Popen(['google-chrome', '--no-first-run', '--no-default-browser-check', '--disable-search-engine-choice-screen', '--user-data-dir=' + data, '--window-size=1100,800', '--window-position=100,50', f'http://127.0.0.1:{PORT}/none'], stderr=sp.DEVNULL)
else:
    open(os.path.join(data, 'gormlin.json'), 'w').write('{"onboarding":"skipped"}')
    err = open(os.path.join(out, 'app.log'), 'w'); sp.Popen([app, '--data-root', data, '--log-level=debug'] + (['--browser-mock-keychain'] if mac else []), stdout=err, stderr=err)
time.sleep(12); shot('start')
# The Next and Previous buttons, read off the first picture of the bar: x and y from the window's place.
NEXT = PREV = None
if os.environ.get('NEXT'): NEXT = tuple(map(int, os.environ['NEXT'].split(','))); PREV = tuple(map(int, os.environ['PREV'].split(',')))
def part(name):
    def run(f):
        if only and name not in only: return
        say(f'\n===== {name} =====')
        try: f()
        except Exception as e: say('BROKEN', name, repr(e))
    return run
@part('long')
def _():
    go('/long'); find('heron', 0.03); shot('long-typed-fast')
    for i in range(2, 6): ui.press('enter'); shot(f'long-enter-{i}', 0.7)
    ui.press('enter'); shot('long-enter-wraps')
    chord('shift', 'enter'); shot('long-shift-enter-wraps-back')
    if NEXT: ui.click(*NEXT); shot('long-next-button'); ui.click(*PREV); shot('long-prev-button')
    ui.press('esc'); shot('long-esc'); chord(MOD, 'f'); shot('long-open-again')
    ui.press('enter'); shot('long-open-again-enter'); ui.press('esc')
@part('own')
def _():
    go('/own'); chord(MOD, 'f'); shot('own-find-of-the-page')
@part('again')
def _():
    go('/box'); find('heron', 0.03); shot('again-first-page'); chord(MOD, 'r') if mac else ui.press('f5'); shot('again-reloaded', 3)
    chord(MOD, 'f'); shot('again-open-after-reload'); ui.write('heron', interval=0.03); shot('again-same-word-after-reload'); ui.press('enter'); shot('again-enter'); ui.press('esc')
@part('slow')
def _():
    go('/long'); find('heron by the lake', 0.5); shot('slow-phrase'); ui.press('esc')
    go('/long'); find('HERON', 0.5); shot('slow-upper'); chord(MOD, 'a'); ui.write('heronx', interval=0.05); shot('no-match'); ui.press('backspace'); shot('after-backspace'); ui.press('esc')
@part('box')
def _():
    go('/box'); find('heron', 0.03); shot('box-typed'); ui.press('enter'); shot('box-enter'); chord('shift', 'enter'); shot('box-shift-enter'); ui.press('esc')
@part('virtual')
def _():
    go('/virtual'); find('heron', 0.03); shot('virtual-typed'); ui.press('enter'); shot('virtual-enter'); ui.press('enter'); shot('virtual-enter-2'); ui.press('esc')
    go('/virtual'); find('heron that is far', 0.03); shot('virtual-not-in-dom'); ui.press('esc')
@part('rows')
def _():
    go('/rows'); find('ospreyx', 0.05); shot('rows-end-nowhere-typed'); ui.press('enter'); shot('rows-end-nowhere', 5); ui.press('backspace'); shot('rows-typed'); ui.press('enter'); shot('rows-searching', 0.4); shot('rows-found', 12)
    ui.press('enter'); shot('rows-enter-again', 12); chord('shift', 'enter'); shot('rows-shift-enter', 12)
    chord(MOD, 'a'); ui.write('nowhere at all', interval=0.03); shot('rows-nowhere-typed'); ui.press('enter'); shot('rows-nowhere-searching', 0.4); ui.press('x'); shot('rows-typing-stops-it', 0.7); ui.press('enter'); shot('rows-nowhere-end', 14)
    chord(MOD, 'a'); ui.write('words that', interval=0.03); shot('rows-many-typed'); chord('shift', 'enter'); shot('rows-many-shift-enter', 2); chord(MOD, 'a'); ui.write('not there', interval=0.03); time.sleep(0.5); ui.press('enter'); time.sleep(0.4); ui.press('esc'); shot('rows-esc-stops-it')
@part('frame')
def _():
    go('/frame'); find('heron', 0.03); shot('frame-typed')
    for i in range(2, 5): ui.press('enter'); shot(f'frame-enter-{i}')
    chord('shift', 'enter'); shot('frame-shift-enter'); ui.press('esc')
@part('late')
def _():
    cmd['n'] = 0; go('/late'); find('heron', 0.03); shot('late-typed'); cmd['n'] = 2; shot('late-text-added', 2)
    for i in range(1, 4): ui.press('enter'); shot(f'late-enter-{i}')
    ui.press('esc')
@part('corner')
def _():
    go('/corner'); find('heron', 0.03); shot('corner-typed'); ui.press('enter'); shot('corner-enter'); ui.press('enter'); shot('corner-enter-far'); ui.press('enter'); shot('corner-back'); ui.press('esc')
@part('tabs')
def _():
    go('/long'); find('heron', 0.03); ui.press('enter'); shot('tabs-found')
    if chrome: chord('ctrl', 't')
    first = WATCH[0]; go('/box'); shot('tabs-other-tab')
    chord('command', str(opened)) if mac else chord('ctrl', 'shift', 'tab'); WATCH[:] = [first]; shot('tabs-back', 2)
    ui.press('enter'); shot('tabs-back-enter')
    chord(MOD, 'f'); shot('tabs-back-ctrl-f'); ui.press('enter'); shot('tabs-back-ctrl-f-enter')
if not chrome: shutil.copyfile(LOG, os.path.join(out, 'gormlin.log.jsonl'))
@part('closed')
def _():
    go('/long'); find('heron', 0.03); ui.press('enter'); shot('closed-found'); first = WATCH[0]
    go('/box'); chord(MOD, 'w'); WATCH[:] = [first]; shot('closed-other-tab', 2)
    ui.press('enter'); shot('closed-other-tab-enter'); chord(MOD, 'a'); ui.write('line 7', interval=0); shot('closed-new-text', 1.5); ui.press('esc')
say('\ndone')
said.close()
os._exit(0)
