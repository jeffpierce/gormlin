import type { ArtifactFrameTheme } from './artifactFrameTheme';

/**
 * The page's own script (scripted frames only). It reports the page's height so the frame can fit it, and keeps the
 * page readable on the app's dark surface the way Word's dark mode does, without repainting the page: a text or border
 * color the artifact named that sits on the app's surface (no opaque background of its own on the way up) and reads
 * below 4.5:1 against it keeps its hue, its chroma is clamped to the gamut, and its OKLCH lightness is flipped and then
 * raised until it reaches 4.5:1. Theme ("auto") text already passes and is left alone, a block that paints its own
 * opaque background keeps its own pairing, a translucent tint is read over the surface under it, and drawings (SVG) and
 * pictures stay as drawn. A lift is a rule in the frame's own stylesheet keyed on the element's data-gormlin-lift, so the
 * page's inline style rewrites cannot erase it; each check reads the page's own colors with the lifts switched off, so a
 * lifted element the page later restyles (its own background pairing, a color that passes) loses its lift. A pass checks
 * at most 3000 elements and queues the rest for the next one. It reports what it changed, cleared and left pending
 * (gormlin-artifact-contrast) so the shell can log it, and whether the page paints its own light body or html
 * (gormlin-artifact-page, with html=true when the page paints its own html and the theme's body surface is switched
 * off so it shows as authored) so the shell can show it as a page.
 * Text the page writes after it loads (added nodes, a style/class/hidden change that reveals text) is checked too: a
 * MutationObserver gathers what changed and checks only those elements and what is under them on the next animation
 * frame (at most every 100 ms; 250 ms when a stylesheet or more than 200 places changed) (phase "late"). The observer watches data-gormlin-lift too, so a page that strips a lift has it put back; the pass's
 * own writes are taken off the observer's queue (takeRecords) so a lift never triggers another pass, and an element is
 * reported once however often it is lifted again. A check that throws is reported once
 * (gormlin-artifact-contrast-error) with its message.
 * It runs inside the sandboxed page, serialized with toString, so it may use nothing from outside its own body.
 * Every window global and DOM/CSSOM method it calls is captured when it starts, in head, before any page script runs,
 * and used only through those captures: a page that replaces getComputedStyle with one that throws, or patches
 * MutationObserver, setAttribute or insertRule, cannot switch the pass off (uifix3 a5 review, html-rv-gcs-throws).
 * JS built-ins (Map, Set, Math, Array, RegExp) are used as they are.
 */
function frameMain(background: string): void {
  const w = window; const apply = Reflect.apply; const describe = Object.getOwnPropertyDescriptor; const protoOf = Object.getPrototypeOf;
  const find = (o: object, k: string): PropertyDescriptor => {
    for (let p: object | null = o; p; p = protoOf(p)) { const d = describe(p, k); if (d) return d; }
    throw new Error(`frame script: no ${k}`);
  };
  const fn = <R = unknown>(o: object, k: string) => { const f = find(o, k).value as (...x: unknown[]) => R; return (self: unknown, a?: unknown, b?: unknown, c?: unknown, d?: unknown): R => apply(f, self, [a, b, c, d]); };
  const get = <R = unknown>(o: object, k: string) => { const f = find(o, k).get as () => R; return (self: unknown): R => apply(f, self, []); };
  const put = (o: object, k: string) => { const f = find(o, k).set as (v: unknown) => void; return (self: unknown, v: unknown): void => { apply(f, self, [v]); }; };
  const E = Element.prototype; const N = Node.prototype;
  const gcs = fn<CSSStyleDeclaration>(w, 'getComputedStyle'); const prop = fn<string>(CSSStyleDeclaration.prototype, 'getPropertyValue');
  const getAttr = fn<string | null>(E, 'getAttribute'); const setAttr = fn(E, 'setAttribute'); const dropAttr = fn(E, 'removeAttribute');
  const byTag = fn<HTMLCollection>(E, 'getElementsByTagName'); const rect = fn<DOMRect>(E, 'getBoundingClientRect'); const ns = get<string | null>(E, 'namespaceURI');
  const parentEl = get<Element | null>(N, 'parentElement'); const firstChild = get<Node | null>(N, 'firstChild'); const nextSib = get<Node | null>(N, 'nextSibling');
  const nodeType = get<number>(N, 'nodeType'); const nodeValue = get<string | null>(N, 'nodeValue'); const nodeName = get<string>(N, 'nodeName');
  const connected = get<boolean>(N, 'isConnected'); const contains = fn<boolean>(N, 'contains'); const append = fn(N, 'appendChild');
  const count = get<number>(HTMLCollection.prototype, 'length'); const itemOf = fn<Element | null>(HTMLCollection.prototype, 'item');
  const bodyOf = get<HTMLElement | null>(Document.prototype, 'body'); const headOf = get<HTMLHeadElement | null>(Document.prototype, 'head');
  const sheetOf = get<CSSStyleSheet | null>(HTMLStyleElement.prototype, 'sheet'); const disable = put(StyleSheet.prototype, 'disabled');
  const insert = fn<number>(CSSStyleSheet.prototype, 'insertRule'); const rulesOf = get<CSSRuleList>(CSSStyleSheet.prototype, 'cssRules'); const ruleCount = get<number>(CSSRuleList.prototype, 'length');
  const listen = fn(EventTarget.prototype, 'addEventListener'); const later = fn<number>(w, 'setTimeout'); const nextFrame = fn<number>(w, 'requestAnimationFrame');
  const perf = w.performance; const clock = fn<number>(perf, 'now'); const height = get<number>(DOMRectReadOnly.prototype, 'height');
  const up = w.parent; const post = (m: unknown): void => { up.postMessage(m, '*'); };
  const Watcher = w.MutationObserver; const observe = fn(Watcher.prototype, 'observe'); const takeRecords = fn(Watcher.prototype, 'takeRecords'); const disconnect = fn(Watcher.prototype, 'disconnect');
  const recType = get<string>(MutationRecord.prototype, 'type'); const recTarget = get<Node>(MutationRecord.prototype, 'target'); const recAdded = get<NodeList>(MutationRecord.prototype, 'addedNodes');
  const listCount = get<number>(NodeList.prototype, 'length'); const listItem = fn<Node | null>(NodeList.prototype, 'item');
  const Sizer = w.ResizeObserver; const sizeObserve = Sizer ? fn(Sizer.prototype, 'observe') : null;
  const C = CanvasRenderingContext2D.prototype; const clear = fn(C, 'clearRect'); const fill = fn(C, 'fillRect'); const paint = put(C, 'fillStyle');
  const pixels = fn<ImageData>(C, 'getImageData'); const pixelData = get<Uint8ClampedArray>(ImageData.prototype, 'data');
  const root = document.documentElement;
  const canvas = document.createElement('canvas'); canvas.width = 1; canvas.height = 1;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  // Any CSS color form, as [r, g, b, alpha 0..1], through a 1px canvas.
  const rgba = (css: string): number[] | null => {
    if (!ctx) return null;
    clear(ctx, 0, 0, 1, 1); paint(ctx, '#000'); paint(ctx, css); fill(ctx, 0, 0, 1, 1);
    const d = pixelData(pixels(ctx, 0, 0, 1, 1)); return [d[0], d[1], d[2], d[3] / 255];
  };
  const lin = (x: number): number => { const v = x / 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
  const lum = (p: number[]): number => 0.2126 * lin(p[0]) + 0.7152 * lin(p[1]) + 0.0722 * lin(p[2]);
  const ratio = (a: number[], b: number[]): number => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const over = (c: number[], bg: number[]): number[] => c[3] >= 1 ? c : [0, 1, 2].map((i) => Math.round(c[i] * c[3] + bg[i] * (1 - c[3]))).concat(1);
  const same = (a: number[], b: number[]): boolean => a[0] === b[0] && a[1] === b[1] && a[2] === b[2];
  const oklab = (p: number[]): number[] => {
    const r = lin(p[0]); const g = lin(p[1]); const b = lin(p[2]);
    const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
    const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
    const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
    return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s];
  };
  // OKLab to sRGB at lightness L; out of gamut, the chroma shrinks (same hue) until it fits.
  const srgb = (L: number, a: number, b: number): number[] => {
    for (let k = 1; ; k *= 0.9) {
      const l = (L + 0.3963377774 * a * k + 0.2158037573 * b * k) ** 3; const m = (L - 0.1055613458 * a * k - 0.0638541728 * b * k) ** 3;
      const s = (L - 0.0894841775 * a * k - 1.291485548 * b * k) ** 3;
      const c = [4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s, -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s, -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s];
      if (k < 0.01 || c.every((x) => x >= -0.001 && x <= 1.001)) {
        return c.map((x) => { const v = Math.min(1, Math.max(0, x)); return Math.round(255 * (v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055)); }).concat(1);
      }
    }
  };
  // Flip the lightness (dark ink on a dark surface becomes light ink), then move it away from the surface until it passes.
  const lift = (c: number[], bg: number[]): string => {
    const [L, a, b] = oklab(c); const up = lum(bg) < 0.18; let out = c;
    for (let t = 1 - L; up ? t <= 1.02 : t >= -0.02; t += up ? 0.02 : -0.02) { out = srgb(Math.min(1, Math.max(0, t)), a, b); if (ratio(out, bg) >= 4.5) break; }
    return `rgb(${out[0]}, ${out[1]}, ${out[2]})`;
  };
  const ours = rgba(background);
  // The theme's body surface (artifactThemeStyle), found before the page's own markup is parsed.
  const themeBody = document.querySelector('style[data-gormlin-theme-body]') as HTMLStyleElement | null;
  // A page that paints its own html (an opaque color or a picture) and leaves body clear is shown as authored: the
  // theme's dark body would cover its html, so that surface is switched off (and on again if the page changes).
  const ownHtml = (body: HTMLElement): boolean => {
    const t = themeBody ? sheetOf(themeBody) : null; if (!t) return false;
    // The theme sheet styles only body, so html is read as it is; most pages paint no html and cost no second style pass.
    const h = gcs(w, root); const hc = rgba(prop(h, 'background-color'));
    if (!((!!hc && hc[3] >= 1) || prop(h, 'background-image') !== 'none')) { disable(t, false); return false; }
    disable(t, true);
    const b = gcs(w, body); const bc = rgba(prop(b, 'background-color'));
    const off = (!bc || bc[3] === 0) && prop(b, 'background-image') === 'none';
    disable(t, off); return off;
  };
  // The surface an element is read on: the app's (a translucent tint composed over it), or null when the element or a
  // block above it paints its own opaque background or a picture. An element that paints the app's own color is on the
  // app's surface whatever is above it (the theme's body inside a page that paints only html light). Remembered per
  // element for one pass.
  let seen = new Map<Element, number[] | null>();
  const surface = (el: Element): number[] | null => {
    const known = seen.get(el); if (known !== undefined) return known;
    const s = gcs(w, el); const q = rgba(prop(s, 'background-color')); const pe = parentEl(el);
    const under = pe ? surface(pe) : ours;
    let found: number[] | null;
    if (prop(s, 'background-image') !== 'none') found = null;
    else if (q && q[3] >= 1 && ours && same(q, ours)) found = ours;
    else if (!under) found = null;
    else if (!q || q[3] === 0) found = under;
    else if (q[3] >= 1) found = same(q, under) ? under : null;
    else found = over(q, under);
    seen.set(el, found); return found;
  };
  const hasText = (el: Element): boolean => { for (let k = firstChild(el); k; k = nextSib(k)) if (nodeType(k) === 3 && /\S/.test(nodeValue(k) ?? '')) return true; return false; };
  const sides = ['top', 'right', 'bottom', 'left'];
  const memo = new Map<string, string>();
  const lifted1 = (c: number[], bg: number[]): string => { const key = `${c.join()}/${bg.join()}`; let v = memo.get(key); if (v === undefined) { v = lift(c, bg); memo.set(key, v); } return v; };
  // The lift an element needs, read from the page's own colors: its declarations, or null when it needs none.
  const decide = (el: Element): string | null => {
    if (ns(el) !== 'http://www.w3.org/1999/xhtml') return null;
    const s = gcs(w, el); if (prop(s, 'display') === 'none') return null;
    const bg = surface(el); if (!bg) return null;
    let decl = '';
    if (prop(s, 'visibility') !== 'hidden' && hasText(el)) {
      const c = rgba(prop(s, 'color'));
      if (c && c[3] > 0 && ratio(over(c, bg), bg) < 4.5) decl += `color:${lifted1(over(c, bg), bg)}!important;`;
    }
    for (const side of sides) {
      if (!(parseFloat(prop(s, `border-${side}-width`)) > 0) || /none|hidden/.test(prop(s, `border-${side}-style`))) continue;
      const c = rgba(prop(s, `border-${side}-color`));
      if (c && c[3] > 0 && ratio(over(c, bg), bg) < 4.5) decl += `border-${side}-color:${lifted1(over(c, bg), bg)}!important;`;
    }
    return decl || null;
  };
  // Lifts are rules in one stylesheet of ours, keyed on data-gormlin-lift (an id in the selector and !important), so a
  // page that rewrites an element's inline style cannot erase one, and switching the sheet off shows the page's colors.
  const sheet = document.createElement('style'); sheet.setAttribute('data-gormlin-lift-sheet', '');
  const rules: string[] = []; const ids = new Map<string, string>();
  // A page that removes the sheet gets it back, and the shell is told (gormlin-artifact-sheet). A page that removes it a
  // third time keeps its own colors: the frame stops checking rather than fight it, and says so.
  let placed = false; let removed = 0; let stopped = false;
  const attach = (): boolean => {
    if (connected(sheet)) return true;
    if (placed) {
      removed += 1; stopped = removed >= 3;
      post({ type: 'gormlin-artifact-sheet', removed, gave_up: stopped });
      if (stopped) { disconnect(watch); queue.clear(); return false; }
    }
    placed = true; append(headOf(document) ?? root, sheet);
    const ss = sheetOf(sheet); if (ss) for (let i = 0; i < rules.length; i += 1) insert(ss, rules[i], i);
    return true;
  };
  const ruleFor = (decl: string): string => {
    let id = ids.get(decl); if (id !== undefined) return id;
    id = String(ids.size + 1); ids.set(decl, id);
    const rule = `[data-gormlin-lift="${id}"]:not(#gormlin-lift-none){${decl}}`; rules.push(rule);
    const ss = sheetOf(sheet); if (ss) insert(ss, rule, ruleCount(rulesOf(ss)));
    return id;
  };
  // Elements waiting to be checked. A pass takes at most 3000 of them; the rest wait for the next pass (16 ms later), so
  // a page with 60,000 elements is checked whole without one long task, and each pass reports what is still pending.
  const queue = new Set<Element>();
  const enqueue = (roots?: Element[]): void => {
    const body = bodyOf(document); if (!body) return;
    for (const top of roots ?? [body]) {
      if (!contains(body, top)) continue;
      queue.add(top); const all = byTag(top, '*');
      for (let i = 0, n = count(all); i < n; i += 1) { const el = itemOf(all, i); if (el) queue.add(el); }
    }
  };
  let changed = 0; let failed = false; let phase = 'load'; let carried = false; let next = 0; let light = false; let html = false;
  const lifted = new WeakSet<Element>();
  const pass = (): void => {
    const body = bodyOf(document); if (stopped || !body || !ours || ours[3] === 0) { queue.clear(); return; }
    if (!attach()) return;
    const own = ownHtml(body);
    const list: Element[] = [];
    for (const el of queue) { queue.delete(el); if (connected(el)) list.push(el); if (list.length >= 3000) break; }
    seen = new Map();
    // Read every element's own colors with all lifts switched off (an element lifted before is judged afresh: a class
    // that gives it its own pairing, or a color that now passes, drops the lift), then write. Nothing paints in between.
    const want: (string | null)[] = [];
    const ss = sheetOf(sheet); if (ss) disable(ss, true);
    try { for (const el of list) want.push(decide(el)); } finally { if (ss) disable(ss, false); }
    const before = changed; let cleared = 0;
    list.forEach((el, i) => {
      const decl = want[i]; const id = decl === null ? null : ruleFor(decl);
      if (getAttr(el, 'data-gormlin-lift') === id) return;
      if (id === null) { dropAttr(el, 'data-gormlin-lift'); cleared += 1; return; }
      setAttr(el, 'data-gormlin-lift', id); if (!lifted.has(el)) { lifted.add(el); changed += 1; }
    });
    const left = queue.size; const added = changed - before;
    if (added || cleared || left || carried) post({ type: 'gormlin-artifact-contrast', changed, added, cleared, checked: list.length, pending: left, drained: carried && !left, phase });
    carried = left > 0;
    if (left && !next) next = later(w, () => { next = 0; run(); }, 16);
    // A page that paints its own light body, or a light html around it, is shown by the shell as a page on the dark card
    // (its colors kept).
    const paints = (el: Element): boolean => { const c = rgba(prop(gcs(w, el), 'background-color')); return !!c && c[3] >= 1 && lum(c) >= 0.4; };
    const now = paints(body) || paints(root);
    if (now !== light || own !== html) { light = now; html = own; post({ type: 'gormlin-artifact-page', light, html }); }
  };
  const run = (): void => {
    try { pass(); } catch (cause) {
      queue.clear(); if (failed) return; failed = true;
      post({ type: 'gormlin-artifact-contrast-error', phase, message: String(cause instanceof Error ? `${cause.name}: ${cause.message}` : cause).slice(0, 200) });
    }
    takeRecords(watch);
  };
  // What the page changed since the last pass: added elements (or the parent of added text), restyled elements.
  // Checked on the next animation frame, before the new text is painted, when the last late pass was at least 100 ms ago
  // (250 ms for a whole-page check); otherwise when that gap is up, so a page that changes every frame is checked at
  // most 10 times a second. Elements the page only added (no restyle, no stylesheet) are checked at once instead, in the
  // observer's microtask, so a steady adder's newest line is never seen or painted dark: at most 5 such checks per
  // 100 ms, each of at most 200 elements; past that the gap applies.
  const pending = new Set<Element>(); let all = false; let timer = 0; let frame = 0; let lastLate = -1e9;
  let restyled = false; let quick = 0; let quickFrom = -1e9;
  const check = (): void => { phase = 'late'; enqueue(all ? undefined : Array.from(pending)); pending.clear(); all = false; restyled = false; run(); };
  const late = (): void => { timer = 0; frame = 0; lastLate = clock(perf); check(); };
  const addedOnly = (): boolean => {
    if (all || restyled || !pending.size) return false;
    const t = clock(perf); if (t - quickFrom >= 100) { quickFrom = t; quick = 0; }
    if (quick >= 5) return false;
    let weight = 0; for (const el of pending) { weight += 1 + count(byTag(el, '*')); if (weight > 200) return false; }
    quick += 1; return true;
  };
  const watch = new Watcher((records) => {
    for (const r of records) {
      const type = recType(r); const target = recTarget(r);
      const at = type === 'characterData' ? parentEl(target) : target as Element;
      if (type === 'childList') {
        const added = recAdded(r);
        for (let i = 0, n = listCount(added); i < n; i += 1) {
          const node = listItem(added, i); if (!node) continue;
          if (/^(STYLE|LINK)$/.test(nodeName(node))) all = true;
          if (nodeType(node) === 1) pending.add(node as Element); else if (at) pending.add(at);
        }
      } else { restyled = true; if (at) pending.add(at); }
      // A stylesheet the page adds, or more than 200 changed places: check the whole page once.
      if (at && /^(STYLE|LINK|HEAD|HTML)$/.test(nodeName(at))) all = true;
    }
    if (pending.size > 200) all = true;
    if (addedOnly()) { check(); return; }
    if (timer || frame || !(pending.size || all)) return;
    const wait = (all ? 250 : 100) - (clock(perf) - lastLate);
    if (wait <= 0) frame = nextFrame(w, late); else timer = later(w, late, wait);
  });
  const load = (): void => { phase = 'load'; enqueue(); run(); };
  const begin = (): void => {
    load();
    observe(watch, root, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['style', 'class', 'hidden', 'open', 'data-gormlin-lift'] });
  };
  const size = (): void => { post({ type: 'gormlin-artifact-size', height: Math.ceil(height(rect(root))) }); };
  listen(document, 'DOMContentLoaded', begin);
  listen(w, 'load', () => {
    load(); size(); later(w, load, 700);
    if (Sizer && sizeObserve) sizeObserve(new Sizer(size), root);
  });
}

export function artifactFrameScript(theme: ArtifactFrameTheme): string {
  const bg = JSON.stringify(theme.background).replace(/</g, '\\u003c');
  return `<script>(${frameMain.toString()})(${bg})</script>`;
}
