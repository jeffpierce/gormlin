import type { ArtifactFrameTheme } from './artifactFrameTheme';

/**
 * The page's own script (scripted frames only). It reports the page's height so the frame can fit it, and keeps the
 * page readable on the app's dark surface the way Word's dark mode does, without repainting the page: a text or border
 * color the artifact named that sits on the app's surface (no opaque background of its own on the way up) and reads
 * below 4.5:1 against it keeps its hue, its chroma is clamped to the gamut, and its OKLCH lightness is flipped and then
 * raised until it reaches 4.5:1. Theme ("auto") text already passes and is left alone, a block that paints its own
 * opaque background keeps its own pairing, a translucent tint is read over the surface under it, and drawings (SVG) and
 * pictures stay as drawn. It reports how many colors it changed (gormlin-artifact-contrast) so the shell can log it.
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
  // The surface an element is read on: the app's (a translucent tint composed over it), or null when the element or a
  // block above it paints its own opaque background or a picture. Remembered per element for one pass.
  let seen = new Map<Element, number[] | null>();
  const surface = (el: Element): number[] | null => {
    const known = seen.get(el); if (known !== undefined) return known;
    const s = getComputedStyle(el); const q = rgba(s.backgroundColor);
    const under = el.parentElement ? surface(el.parentElement) : ours;
    let found: number[] | null;
    if (!under || s.backgroundImage !== 'none') found = null;
    else if (!q || q[3] === 0) found = under;
    else if (q[3] >= 1) found = same(q, under) ? under : null;
    else found = over(q, under);
    seen.set(el, found); return found;
  };
  const hasText = (el: Element): boolean => { for (let k = el.firstChild; k; k = k.nextSibling) if (k.nodeType === 3 && /\S/.test(k.nodeValue ?? '')) return true; return false; };
  const sides = ['top', 'right', 'bottom', 'left'];
  let changed = 0;
  const check = (): void => {
    const body = document.body; if (!body || !ours || ours[3] === 0) return;
    seen = new Map();
    const all = body.getElementsByTagName('*'); const list: Element[] = [body];
    for (let i = 0; i < Math.min(all.length, 3000); i += 1) list.push(all[i]);
    const before = changed;
    for (const el of list) {
      if (el.namespaceURI !== 'http://www.w3.org/1999/xhtml') continue;
      const s = getComputedStyle(el); if (s.display === 'none') continue;
      const bg = surface(el); if (!bg) continue;
      const style = (el as HTMLElement).style;
      if (s.visibility !== 'hidden' && hasText(el)) {
        const c = rgba(s.color);
        if (c && c[3] > 0 && ratio(over(c, bg), bg) < 4.5) { style.setProperty('color', lift(over(c, bg), bg), 'important'); changed += 1; }
      }
      for (const side of sides) {
        if (!(parseFloat(s.getPropertyValue(`border-${side}-width`)) > 0) || /none|hidden/.test(s.getPropertyValue(`border-${side}-style`))) continue;
        const c = rgba(s.getPropertyValue(`border-${side}-color`));
        if (c && c[3] > 0 && ratio(over(c, bg), bg) < 4.5) { style.setProperty(`border-${side}-color`, lift(over(c, bg), bg), 'important'); changed += 1; }
      }
    }
    if (changed !== before) parent.postMessage({ type: 'gormlin-artifact-contrast', changed, checked: list.length }, '*');
  };
  const size = (): void => { parent.postMessage({ type: 'gormlin-artifact-size', height: Math.ceil(root.getBoundingClientRect().height) }, '*'); };
  document.addEventListener('DOMContentLoaded', check);
  addEventListener('load', () => {
    check(); size(); setTimeout(check, 700);
    if (window.ResizeObserver) new ResizeObserver(size).observe(root);
  });
}

export function artifactFrameScript(theme: ArtifactFrameTheme): string {
  const bg = JSON.stringify(theme.background).replace(/</g, '\\u003c');
  return `<script>(${frameMain.toString()})(${bg})</script>`;
}
