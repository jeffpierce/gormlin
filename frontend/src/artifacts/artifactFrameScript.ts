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
 */
function frameMain(background: string): void {
  const root = document.documentElement;
  const canvas = document.createElement('canvas'); canvas.width = 1; canvas.height = 1;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  // Any CSS color form, as [r, g, b, alpha 0..1], through a 1px canvas.
  const rgba = (css: string): number[] | null => {
    if (!ctx) return null;
    ctx.clearRect(0, 0, 1, 1); ctx.fillStyle = '#000'; ctx.fillStyle = css; ctx.fillRect(0, 0, 1, 1);
    const d = ctx.getImageData(0, 0, 1, 1).data; return [d[0], d[1], d[2], d[3] / 255];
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
    const t = themeBody?.sheet; if (!t) return false;
    // The theme sheet styles only body, so html is read as it is; most pages paint no html and cost no second style pass.
    const h = getComputedStyle(root); const hc = rgba(h.backgroundColor);
    if (!((!!hc && hc[3] >= 1) || h.backgroundImage !== 'none')) { t.disabled = false; return false; }
    t.disabled = true;
    const b = getComputedStyle(body); const bc = rgba(b.backgroundColor);
    const off = (!bc || bc[3] === 0) && b.backgroundImage === 'none';
    t.disabled = off; return off;
  };
  // The surface an element is read on: the app's (a translucent tint composed over it), or null when the element or a
  // block above it paints its own opaque background or a picture. An element that paints the app's own color is on the
  // app's surface whatever is above it (the theme's body inside a page that paints only html light). Remembered per
  // element for one pass.
  let seen = new Map<Element, number[] | null>();
  const surface = (el: Element): number[] | null => {
    const known = seen.get(el); if (known !== undefined) return known;
    const s = getComputedStyle(el); const q = rgba(s.backgroundColor);
    const under = el.parentElement ? surface(el.parentElement) : ours;
    let found: number[] | null;
    if (s.backgroundImage !== 'none') found = null;
    else if (q && q[3] >= 1 && ours && same(q, ours)) found = ours;
    else if (!under) found = null;
    else if (!q || q[3] === 0) found = under;
    else if (q[3] >= 1) found = same(q, under) ? under : null;
    else found = over(q, under);
    seen.set(el, found); return found;
  };
  const hasText = (el: Element): boolean => { for (let k = el.firstChild; k; k = k.nextSibling) if (k.nodeType === 3 && /\S/.test(k.nodeValue ?? '')) return true; return false; };
  const sides = ['top', 'right', 'bottom', 'left'];
  const memo = new Map<string, string>();
  const lifted1 = (c: number[], bg: number[]): string => { const key = `${c.join()}/${bg.join()}`; let v = memo.get(key); if (v === undefined) { v = lift(c, bg); memo.set(key, v); } return v; };
  // The lift an element needs, read from the page's own colors: its declarations, or null when it needs none.
  const decide = (el: Element): string | null => {
    if (el.namespaceURI !== 'http://www.w3.org/1999/xhtml') return null;
    const s = getComputedStyle(el); if (s.display === 'none') return null;
    const bg = surface(el); if (!bg) return null;
    let decl = '';
    if (s.visibility !== 'hidden' && hasText(el)) {
      const c = rgba(s.color);
      if (c && c[3] > 0 && ratio(over(c, bg), bg) < 4.5) decl += `color:${lifted1(over(c, bg), bg)}!important;`;
    }
    for (const side of sides) {
      if (!(parseFloat(s.getPropertyValue(`border-${side}-width`)) > 0) || /none|hidden/.test(s.getPropertyValue(`border-${side}-style`))) continue;
      const c = rgba(s.getPropertyValue(`border-${side}-color`));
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
    if (sheet.isConnected) return true;
    if (placed) {
      removed += 1; stopped = removed >= 3;
      parent.postMessage({ type: 'gormlin-artifact-sheet', removed, gave_up: stopped }, '*');
      if (stopped) { watch.disconnect(); queue.clear(); return false; }
    }
    placed = true; (document.head ?? root).appendChild(sheet); rules.forEach((rule, i) => sheet.sheet?.insertRule(rule, i));
    return true;
  };
  const ruleFor = (decl: string): string => {
    let id = ids.get(decl); if (id !== undefined) return id;
    id = String(ids.size + 1); ids.set(decl, id);
    const rule = `[data-gormlin-lift="${id}"]:not(#gormlin-lift-none){${decl}}`; rules.push(rule); sheet.sheet?.insertRule(rule, sheet.sheet.cssRules.length);
    return id;
  };
  // Elements waiting to be checked. A pass takes at most 3000 of them; the rest wait for the next pass (16 ms later), so
  // a page with 60,000 elements is checked whole without one long task, and each pass reports what is still pending.
  const queue = new Set<Element>();
  const enqueue = (roots?: Element[]): void => {
    const body = document.body; if (!body) return;
    for (const top of roots ?? [body]) {
      if (!body.contains(top)) continue;
      queue.add(top); const all = top.getElementsByTagName('*');
      for (let i = 0; i < all.length; i += 1) queue.add(all[i]);
    }
  };
  let changed = 0; let failed = false; let phase = 'load'; let carried = false; let next = 0; let light = false; let html = false;
  const lifted = new WeakSet<Element>();
  const pass = (): void => {
    const body = document.body; if (stopped || !body || !ours || ours[3] === 0) { queue.clear(); return; }
    if (!attach()) return;
    const own = ownHtml(body);
    const list: Element[] = [];
    for (const el of queue) { queue.delete(el); if (el.isConnected) list.push(el); if (list.length >= 3000) break; }
    seen = new Map();
    // Read every element's own colors with all lifts switched off (an element lifted before is judged afresh: a class
    // that gives it its own pairing, or a color that now passes, drops the lift), then write. Nothing paints in between.
    const want: (string | null)[] = [];
    if (sheet.sheet) sheet.sheet.disabled = true;
    try { for (const el of list) want.push(decide(el)); } finally { if (sheet.sheet) sheet.sheet.disabled = false; }
    const before = changed; let cleared = 0;
    list.forEach((el, i) => {
      const decl = want[i]; const id = decl === null ? null : ruleFor(decl);
      if (el.getAttribute('data-gormlin-lift') === id) return;
      if (id === null) { el.removeAttribute('data-gormlin-lift'); cleared += 1; return; }
      el.setAttribute('data-gormlin-lift', id); if (!lifted.has(el)) { lifted.add(el); changed += 1; }
    });
    const left = queue.size; const added = changed - before;
    if (added || cleared || left || carried) parent.postMessage({ type: 'gormlin-artifact-contrast', changed, added, cleared, checked: list.length, pending: left, drained: carried && !left, phase }, '*');
    carried = left > 0;
    if (left && !next) next = window.setTimeout(() => { next = 0; run(); }, 16);
    // A page that paints its own light body, or a light html around it, is shown by the shell as a page on the dark card
    // (its colors kept).
    const paints = (el: Element): boolean => { const c = rgba(getComputedStyle(el).backgroundColor); return !!c && c[3] >= 1 && lum(c) >= 0.4; };
    const now = paints(body) || paints(root);
    if (now !== light || own !== html) { light = now; html = own; parent.postMessage({ type: 'gormlin-artifact-page', light, html }, '*'); }
  };
  const run = (): void => {
    try { pass(); } catch (cause) {
      queue.clear(); if (failed) return; failed = true;
      parent.postMessage({ type: 'gormlin-artifact-contrast-error', phase, message: String(cause instanceof Error ? `${cause.name}: ${cause.message}` : cause).slice(0, 200) }, '*');
    }
    watch.takeRecords();
  };
  // What the page changed since the last pass: added elements (or the parent of added text), restyled elements.
  // Checked on the next animation frame, before the new text is painted, when the last late pass was at least 100 ms ago
  // (250 ms for a whole-page check); otherwise when that gap is up, so a page that changes every frame is checked at
  // most 10 times a second.
  const pending = new Set<Element>(); let all = false; let timer = 0; let frame = 0; let lastLate = -1e9;
  const late = (): void => {
    timer = 0; frame = 0; lastLate = performance.now(); phase = 'late'; enqueue(all ? undefined : Array.from(pending)); pending.clear(); all = false; run();
  };
  const watch = new MutationObserver((records) => {
    for (const r of records) {
      const at = r.type === 'characterData' ? r.target.parentElement : r.target as Element;
      if (r.type === 'childList') r.addedNodes.forEach((n) => { if (/^(STYLE|LINK)$/.test(n.nodeName)) all = true; if (n.nodeType === 1) pending.add(n as Element); else if (at) pending.add(at); });
      else if (at) pending.add(at);
      // A stylesheet the page adds, or more than 200 changed places: check the whole page once.
      if (at && /^(STYLE|LINK|HEAD|HTML)$/.test(at.nodeName)) all = true;
    }
    if (pending.size > 200) all = true;
    if (timer || frame || !(pending.size || all)) return;
    const wait = (all ? 250 : 100) - (performance.now() - lastLate);
    if (wait <= 0) frame = requestAnimationFrame(late); else timer = window.setTimeout(late, wait);
  });
  const load = (): void => { phase = 'load'; enqueue(); run(); };
  const begin = (): void => {
    load();
    watch.observe(root, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['style', 'class', 'hidden', 'open', 'data-gormlin-lift'] });
  };
  const size = (): void => { parent.postMessage({ type: 'gormlin-artifact-size', height: Math.ceil(root.getBoundingClientRect().height) }, '*'); };
  document.addEventListener('DOMContentLoaded', begin);
  addEventListener('load', () => {
    load(); size(); setTimeout(load, 700);
    if (window.ResizeObserver) new ResizeObserver(size).observe(root);
  });
}

export function artifactFrameScript(theme: ArtifactFrameTheme): string {
  const bg = JSON.stringify(theme.background).replace(/</g, '\\u003c');
  return `<script>(${frameMain.toString()})(${bg})</script>`;
}
