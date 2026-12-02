// Numbers for the artifact render harness (artifact-shots.mjs), so a shot is judged by measurement and not only by eye:
// per text node contrast against the surface it actually sits on (inside each artifact frame and in the shell around
// it), the frame's own surface, spreadsheet cell wrapping and sideways scroll, code gutter numbers, empty code blocks,
// and the screenshot's white pixels.
import { inflateSync } from 'node:zlib';

/**
 * Runs in a document (the top page, or an artifact frame's isolated world). fallback is the color behind a document
 * whose own root is transparent. Returns contrast for every visible text node, worst first.
 */
export function measureDocument(fallback) {
  const canvas = document.createElement('canvas'); canvas.width = 1; canvas.height = 1;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  const rgba = (css) => { ctx.clearRect(0, 0, 1, 1); ctx.fillStyle = '#000'; ctx.fillStyle = css; ctx.fillRect(0, 0, 1, 1); const d = ctx.getImageData(0, 0, 1, 1).data; return [d[0], d[1], d[2], d[3] / 255]; };
  const lin = (x) => { const v = x / 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
  const lum = (p) => 0.2126 * lin(p[0]) + 0.7152 * lin(p[1]) + 0.0722 * lin(p[2]);
  const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const over = (c, bg) => (c[3] >= 1 ? c : [0, 1, 2].map((i) => Math.round(c[i] * c[3] + bg[i] * (1 - c[3]))).concat(1));
  const hex = (p) => `#${p.slice(0, 3).map((x) => Math.round(x).toString(16).padStart(2, '0')).join('')}`;
  const base = rgba(fallback || '#000');
  // The surface under el: its own and its ancestors' backgrounds composed down to the first opaque one.
  const surface = (el) => {
    const layers = []; let image = false;
    for (let at = el; at; at = at.parentElement) {
      const s = getComputedStyle(at);
      if (s.backgroundImage !== 'none') image = true;
      const c = rgba(s.backgroundColor); if (c[3] > 0) layers.push(c);
      if (c[3] >= 1) break;
    }
    let bg = layers.length && layers[layers.length - 1][3] >= 1 ? layers.pop() : base;
    while (layers.length) bg = over(layers.pop(), bg);
    return { bg, image };
  };
  const walker = document.createTreeWalker(document.body ?? document.documentElement, NodeFilter.SHOW_TEXT);
  const rows = [];
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const el = node.parentElement; const text = (node.nodeValue ?? '').trim();
    if (!el || !text || /^(SCRIPT|STYLE|NOSCRIPT|TITLE|OPTION)$/.test(el.tagName)) continue;
    if (el.checkVisibility && !el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue;
    const range = document.createRange(); range.selectNodeContents(node); const box = range.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) continue;
    const s = getComputedStyle(el); const { bg, image } = surface(el); const fg = over(rgba(s.color), bg);
    rows.push({ text: text.slice(0, 48), tag: el.tagName.toLowerCase(), color: s.color, fg: hex(fg), bg: hex(bg), ratio: Math.round(ratio(fg, bg) * 100) / 100, image });
  }
  rows.sort((a, b) => a.ratio - b.ratio);
  // Every drawn border side against the surface its element sits on.
  const borders = [];
  for (const el of document.querySelectorAll('body, body *')) {
    const s = getComputedStyle(el); if (s.display === 'none') continue;
    for (const side of ['top', 'right', 'bottom', 'left']) {
      if (!(parseFloat(s.getPropertyValue(`border-${side}-width`)) > 0) || /none|hidden/.test(s.getPropertyValue(`border-${side}-style`))) continue;
      const { bg } = surface(el.parentElement ?? el); const c = over(rgba(s.getPropertyValue(`border-${side}-color`)), bg);
      borders.push({ tag: el.tagName.toLowerCase(), side, color: hex(c), bg: hex(bg), ratio: Math.round(ratio(c, bg) * 100) / 100 });
    }
  }
  borders.sort((a, b) => a.ratio - b.ratio);
  const root = getComputedStyle(document.documentElement); const body = document.body ? getComputedStyle(document.body) : null;
  const csp = document.querySelector('meta[http-equiv="Content-Security-Policy"]')?.getAttribute('content') ?? '';
  return { url: location.href.slice(0, 60), csp, html_bg: root.backgroundColor, body_bg: body?.backgroundColor ?? '', body_color: body?.color ?? '',
    text_nodes: rows.length, min_ratio: rows[0]?.ratio ?? null, below_4_5: rows.filter((row) => row.ratio < 4.5 && !row.image).length, worst: rows.slice(0, 6), all: rows.length <= 40 ? rows : undefined,
    borders: borders.length, border_min_ratio: borders[0]?.ratio ?? null, borders_below_4_5: borders.filter((b) => b.ratio < 4.5).length, worst_borders: borders.slice(0, 4) };
}

/** Runs in the top page: spreadsheet, code gutter, markdown code blocks and the frames' notes. */
export function measureShell() {
  // Lines of text in el: the distinct tops of its text nodes' line boxes (element boxes inside it are not counted).
  const lines = (el) => {
    const tops = new Set(); const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    for (let node = walk.nextNode(); node; node = walk.nextNode()) { const range = document.createRange(); range.selectNodeContents(node); for (const r of range.getClientRects()) if (r.width > 0) tops.add(Math.round(r.top)); }
    return tops.size;
  };
  // Scrolled 300px right and 60px down (then back): do the header row and the row numbers stay at the scroller's edges?
  const stuck = (scroll) => {
    const head = scroll.querySelector('thead th:nth-child(2)'); const num = scroll.querySelector('tbody tr:nth-child(3) th'); if (!head || !num) return {};
    const left = scroll.scrollLeft; const top = scroll.scrollTop; scroll.scrollLeft = 300; scroll.scrollTop = 60;
    const box = scroll.getBoundingClientRect(); const out = { scrolled_by: [scroll.scrollLeft, scroll.scrollTop], header_top_offset: Math.round(head.getBoundingClientRect().top - box.top), row_number_left_offset: Math.round(num.getBoundingClientRect().left - box.left) };
    scroll.scrollLeft = left; scroll.scrollTop = top; return out;
  };
  const sheets = Array.from(document.querySelectorAll('.gormlinArtifact__sheetScroll'), (scroll) => {
    const cells = Array.from(scroll.querySelectorAll('th,td')).filter((cell) => cell.textContent.trim());
    const counts = cells.map(lines); const head = scroll.querySelector('thead');
    const aa = Array.from(scroll.querySelectorAll('thead th')).find((th) => th.textContent === 'AA');
    return { columns: scroll.querySelectorAll('thead th').length - 1, scrollWidth: scroll.scrollWidth, clientWidth: scroll.clientWidth, scrolls_sideways: scroll.scrollWidth > scroll.clientWidth,
      cells: cells.length, wrapped_cells: counts.filter((n) => n > 1).length, max_lines_in_a_cell: Math.max(0, ...counts), aa_header_lines: aa ? lines(aa) : null,
      header_position: head ? getComputedStyle(head).position : null, row_number_position: (() => { const th = scroll.querySelector('tbody th'); return th ? getComputedStyle(th).position : null; })(),
      cell_white_space: (() => { const td = scroll.querySelector('td'); return td ? getComputedStyle(td).whiteSpace : null; })(),
      titled_cells: scroll.querySelectorAll('td[title]').length, ...stuck(scroll) };
  });
  const gutters = Array.from(document.querySelectorAll('.gormlinArtifact__lineNumbers'), (ol) => {
    const items = Array.from(ol.querySelectorAll('li')); const code = ol.parentElement?.querySelector('pre');
    const codeLines = code ? code.textContent.replace(/\n$/, '').split('\n').length : null;
    const marker = items[0] ? getComputedStyle(items[0]).listStyleType : null;
    // Each number's line against the code line beside it.
    let drift = 0;
    if (code) { const range = document.createRange(); range.selectNodeContents(code); const tops = Array.from(new Set(Array.from(range.getClientRects(), (r) => Math.round(r.top)))).sort((a, b) => a - b);
      items.forEach((li, i) => { const r = document.createRange(); r.selectNodeContents(li); if (tops[i] !== undefined) drift = Math.max(drift, Math.abs(Math.round(r.getBoundingClientRect().top) - tops[i])); }); }
    return { numbers: items.length, code_lines: codeLines, list_marker: marker, shows_two_numbers_per_line: marker !== 'none', max_drift_px: drift };
  });
  const codeBlocks = Array.from(document.querySelectorAll('.gormlinArtifact pre'), (pre) => ({ chars: pre.textContent.trim().length, copy: !!pre.closest('div')?.querySelector('button') }));
  const notes = Array.from(document.querySelectorAll('[role=alert]'), (el) => el.textContent.trim().slice(0, 100));
  const frames = Array.from(document.querySelectorAll('iframe'), (frame) => { const r = frame.getBoundingClientRect(); const s = getComputedStyle(frame);
    return { name: frame.name, sandbox: frame.getAttribute('sandbox'), width: Math.round(r.width), height: Math.round(r.height),
      page_frame: frame.classList.contains('gormlinArtifact__frame--page'), border: `${s.borderTopWidth} ${s.borderTopStyle} ${s.borderTopColor}`, margin: s.margin, shadow: s.boxShadow !== 'none' }; });
  const ring = typeof window.__shotsDiagnostics === 'function' ? window.__shotsDiagnostics() : [];
  const events = ring.filter((e) => /^artifact\./.test(e.kind) && e.kind !== 'artifact.shown').slice(-8).map((e) => ({ kind: e.kind, level: e.level, ...e.fields }));
  // Round-1 results to keep: one card per artifact, no 1969 date, Download a styled control, 12.5px controls.
  const controls = Array.from(document.querySelectorAll('.gormlinArtifact button, .gormlinArtifact a.gormlinArtifact__button, .gormlinArtifactLibrary button, .boardArtifactSlot button'), (el) => parseFloat(getComputedStyle(el).fontSize));
  const download = Array.from(document.querySelectorAll('.gormlinArtifact a, .gormlinArtifact button')).find((el) => el.textContent.trim() === 'Download');
  const archive = document.querySelector('.gormlinArtifact__archive');
  const keep = { artifact_cards: document.querySelectorAll('.gormlinArtifact').length, says_1969: document.body.textContent.includes('1969'),
    iframes: document.querySelectorAll('iframe').length, // one sandbox frame per html artifact
    archive_entries: archive ? archive.querySelectorAll('li').length : null, archive_summary: archive ? archive.querySelector('strong')?.textContent ?? '' : null,
    control_font_px: controls.length ? [Math.min(...controls), Math.max(...controls)] : null,
    download: download ? { tag: download.tagName.toLowerCase(), border: getComputedStyle(download).borderTopStyle, min_height: getComputedStyle(download).minHeight } : null };
  return { keep, events, sheets, gutters, markdown_code_blocks: codeBlocks, empty_code_blocks: codeBlocks.filter((b) => b.chars === 0).length, notes, frames,
    surface: getComputedStyle(document.documentElement).getPropertyValue('--color-surface-base').trim() };
}

/**
 * Runs in an artifact frame (awaited): every [data-shots-probe] element's text contrast against the surface it sits on,
 * sampled once per animation frame for 120 frames (does a lift ever show, does it flicker), and its last colors.
 */
export async function measureProbes(fallback) {
  const probes = Array.from(document.querySelectorAll('[data-shots-probe]'));
  if (!probes.length) return null;
  const canvas = document.createElement('canvas'); canvas.width = 1; canvas.height = 1;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  const rgba = (css) => { ctx.clearRect(0, 0, 1, 1); ctx.fillStyle = '#000'; ctx.fillStyle = css; ctx.fillRect(0, 0, 1, 1); const d = ctx.getImageData(0, 0, 1, 1).data; return [d[0], d[1], d[2], d[3] / 255]; };
  const lin = (x) => { const v = x / 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
  const lum = (p) => 0.2126 * lin(p[0]) + 0.7152 * lin(p[1]) + 0.0722 * lin(p[2]);
  const over = (c, bg) => (c[3] >= 1 ? c : [0, 1, 2].map((i) => Math.round(c[i] * c[3] + bg[i] * (1 - c[3]))).concat(1));
  const base = rgba(fallback || '#000');
  const read = (el) => {
    let bg = null; const layers = [];
    for (let at = el; at; at = at.parentElement) { const c = rgba(getComputedStyle(at).backgroundColor); if (c[3] > 0) layers.push(c); if (c[3] >= 1) { bg = layers.pop(); break; } }
    bg = bg ?? base; while (layers.length) bg = over(layers.pop(), bg);
    const s = getComputedStyle(el); const fg = over(rgba(s.color), bg); const x = lum(fg); const y = lum(bg);
    return { color: s.color, bg: `rgb(${bg.slice(0, 3).join(', ')})`, lift: el.getAttribute('data-gormlin-lift'), inline: el.getAttribute('style'), ratio: Math.round(((Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)) * 100) / 100 };
  };
  const below = probes.map(() => 0); const min = probes.map(() => Infinity);
  for (let f = 0; f < 120; f += 1) {
    await new Promise((ok) => requestAnimationFrame(ok));
    probes.forEach((el, i) => { const r = read(el).ratio; if (r < 4.5) below[i] += 1; min[i] = Math.min(min[i], r); });
  }
  return probes.map((el, i) => ({ id: el.id, frames: 120, frames_below_4_5: below[i], min_ratio: min[i], last: read(el) }));
}

/**
 * Runs in the top page (awaited): the viewer's PDF zoom. The first page's rendered width against the viewer body's
 * width at the default zoom, after Zoom out to the lowest step and after Zoom in to 130%, then Reset zoom again.
 */
export async function measureZoom() {
  const wait = (ms) => new Promise((ok) => setTimeout(ok, ms));
  const body = document.querySelector('.gormlinArtifact__viewerBody'); const img = body?.querySelector('img');
  const button = (label) => Array.from(document.querySelectorAll('button')).find((b) => b.getAttribute('aria-label') === label || b.textContent.trim() === label);
  if (!body || !img || !button('Zoom in')) return null;
  for (let i = 0; i < 40 && !(img.complete && img.naturalWidth); i += 1) await wait(100);
  const label = () => Array.from(button('Zoom in').parentElement.querySelectorAll('span')).map((s) => s.textContent.trim()).find((t) => /%$/.test(t)) ?? '';
  const read = () => { const width = img.getBoundingClientRect().width; const inner = body.clientWidth - parseFloat(getComputedStyle(body).paddingLeft) - parseFloat(getComputedStyle(body).paddingRight);
    return { label: label(), page_width: Math.round(width), natural_width: img.naturalWidth, viewer_content_width: Math.round(inner), scale_of_viewer: Math.round((width / inner) * 100) / 100,
      body_scroll_width: body.scrollWidth, body_client_width: body.clientWidth, sideways_scroll: body.scrollWidth > body.clientWidth + 1, page_left_px: Math.round(img.getBoundingClientRect().left - body.getBoundingClientRect().left) }; };
  const press = async (name, times) => { for (let i = 0; i < times; i += 1) { button(name).click(); await wait(60); } await wait(150); };
  const out = { default: read() };
  await press('Zoom out', 6); out.zoom_out = read();
  await press('Reset zoom', 1); await press('Zoom in', 3); out.zoom_in = read();
  await press('Reset zoom', 1); out.reset = read();
  return out;
}

/** Decodes an 8-bit, non-interlaced RGB/RGBA PNG (what Page.captureScreenshot writes). */
export function decodePng(buf) {
  let at = 8; let width = 0; let height = 0; let type = 0; const idat = [];
  while (at < buf.length) {
    const len = buf.readUInt32BE(at); const kind = buf.toString('latin1', at + 4, at + 8); const body = buf.subarray(at + 8, at + 8 + len);
    if (kind === 'IHDR') { width = body.readUInt32BE(0); height = body.readUInt32BE(4); type = body[9]; if (body[8] !== 8 || body[12] !== 0) throw new Error('png: only 8-bit non-interlaced'); }
    if (kind === 'IDAT') idat.push(body);
    at += 12 + len;
  }
  const bpp = type === 6 ? 4 : type === 2 ? 3 : 0; if (!bpp) throw new Error(`png: color type ${type}`);
  const raw = inflateSync(Buffer.concat(idat)); const stride = width * bpp; const out = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y += 1) {
    const filter = raw[y * (stride + 1)]; const line = raw.subarray(y * (stride + 1) + 1, (y + 1) * (stride + 1));
    for (let x = 0; x < stride; x += 1) {
      const a = x >= bpp ? out[y * stride + x - bpp] : 0; const b = y > 0 ? out[(y - 1) * stride + x] : 0; const c = x >= bpp && y > 0 ? out[(y - 1) * stride + x - bpp] : 0;
      const p = a + b - c; const pa = Math.abs(p - a); const pb = Math.abs(p - b); const pc = Math.abs(p - c);
      const pred = [0, a, b, (a + b) >> 1, pa <= pb && pa <= pc ? a : pb <= pc ? b : c][filter];
      out[y * stride + x] = (line[x] + pred) & 255;
    }
  }
  return { width, height, bpp, pixels: out };
}

/** White pixels (every channel >= 250) and the longest white run on one row: page area, not light text glyphs. */
export function whiteArea(png) {
  const { width, height, bpp, pixels } = decodePng(png);
  let white = 0; let longest = 0; let rows = 0;
  for (let y = 0; y < height; y += 1) {
    let run = 0; let rowLongest = 0;
    for (let x = 0; x < width; x += 1) {
      const i = (y * width + x) * bpp;
      if (pixels[i] >= 250 && pixels[i + 1] >= 250 && pixels[i + 2] >= 250) { white += 1; run += 1; if (run > rowLongest) rowLongest = run; } else run = 0;
    }
    if (rowLongest >= 100) rows += 1;
    if (rowLongest > longest) longest = rowLongest;
  }
  return { white_pixels: white, total_pixels: width * height, longest_white_run: longest, rows_with_100px_white_run: rows };
}
