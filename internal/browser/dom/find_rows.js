// Find in page on a page whose own scroller holds only the rows near its visible part. Each call answers at once; the
// host (cmd/gormlin/browserfind_rows.go) calls it again until the page has drawn. op is one of
//   probe  is there such a scroller?
//   start  remember the scroller and where it stands
//   move   scroll on so that the last row read stands at the edge of the visible part; past the end, once, to the other end
//   read   once the rows are drawn: look for the text in those not read yet, and put the caret where it begins
//   back   put the scroller where it was and forget it
//   drop   forget it
(function (op, query, dir) {
  const KEY = Symbol.for('gormlin.find');
  const root = document.scrollingElement;
  const pictures = 'img,video,canvas,svg,iframe,object,embed,input,textarea,select,button';
  const edges = (box) => { const top = box === root ? 0 : box.getBoundingClientRect().top + box.clientTop; return { top, bottom: top + box.clientHeight }; };
  // Every text node with something in it and every picture, with its place on the screen. An empty spacer is neither.
  const contents = (box) => {
    const all = [], walk = document.createTreeWalker(box, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      const text = n.nodeType === Node.TEXT_NODE;
      if (text ? !/\S/.test(n.data) : !n.matches(pictures)) continue;
      const r = (text ? n.parentElement : n).getBoundingClientRect();
      if (r.height > 0) all.push({ node: n, text, top: r.top, bottom: r.bottom });
    }
    return all;
  };
  // The tallest stretch from top to bottom in which nothing stands.
  const hole = (all, top, bottom) => {
    let widest = 0, at = top;
    for (const c of all.slice().sort((a, b) => a.top - b.top)) { if (c.top > at) widest = Math.max(widest, Math.min(c.top, bottom) - at); at = Math.max(at, c.bottom); if (at >= bottom) return widest; }
    return Math.max(widest, bottom - at);
  };
  const scroller = () => {
    let best = null, area = 0;
    for (const box of [root, ...document.querySelectorAll('*')]) {
      if (!box || box.clientHeight < 100 || box.scrollHeight <= 2 * box.clientHeight) continue;
      if (box === root ? /hidden|clip/.test(getComputedStyle(document.body).overflowY + getComputedStyle(root).overflowY) : !/auto|scroll/.test(getComputedStyle(box).overflowY)) continue;
      const size = box.clientHeight * box.clientWidth;
      if (size <= area) continue;
      const reversed = box !== root && /reverse/.test(getComputedStyle(box).flexDirection);
      const start = edges(box).top - (reversed ? box.scrollHeight - box.clientHeight + box.scrollTop : box.scrollTop);
      if (hole(contents(box), start, start + box.scrollHeight) > box.clientHeight) { best = box; area = size; }
    }
    return best;
  };
  const answer = (o) => JSON.stringify(o);
  if (op === 'probe') return answer({ partial: scroller() !== null });
  if (op === 'start') {
    const box = scroller();
    if (!box) return answer({ partial: false });
    const texts = contents(box).filter((c) => c.text), last = texts[dir > 0 ? texts.length - 1 : 0];
    window[KEY] = { box, origin: box.scrollTop, moved: 0, turned: false, edge: last?.node, edgeText: last?.node.data, drawn: '' };
    return answer({ partial: true });
  }
  const s = window[KEY];
  if (!s || !s.box.isConnected) return answer({ done: true });
  const { box } = s, view = edges(box);
  const scroll = (top) => box.scrollTo({ top, behavior: 'instant' });
  if (op === 'back') { scroll(s.origin); delete window[KEY]; return answer({}); }
  if (op === 'drop') { delete window[KEY]; return answer({}); }
  // A list may use one row's node again for another row; then the text is another one.
  const known = s.edge && box.contains(s.edge) && s.edge.data === s.edgeText;
  if (op === 'move') {
    const before = box.scrollTop;
    let by = 0;
    if (known) { const r = s.edge.parentElement.getBoundingClientRect(); by = dir > 0 ? r.top - view.top : r.bottom - view.bottom; }
    if (by * dir < 1) by = dir * 0.9 * box.clientHeight;
    scroll(before + by);
    s.drawn = '';
    const moved = Math.abs(box.scrollTop - before);
    s.moved += moved;
    if (moved >= 1) return answer({ done: s.moved > box.scrollHeight + 2 * box.clientHeight });
    if (s.turned) return answer({ done: true });
    s.turned = true; s.edge = null;
    scroll(dir > 0 ? -box.scrollHeight : box.scrollHeight);
    return answer({});
  }
  // read: drawn is when the visible part is filled and nothing has moved since the call before.
  const all = contents(box), here = all.length + ':' + all.reduce((sum, c) => sum + c.top, 0) + ':' + (all[0]?.node.data ?? '');
  const settled = here === s.drawn, empty = hole(all, view.top, view.bottom) > box.clientHeight / 2;
  s.drawn = here;
  if (!settled || empty) return answer({ waiting: true, empty });
  // The new rows as one text: letters without case and accents, any space as one, a new line where a block ends.
  const letters = [], places = [];
  const fold = (c) => c.normalize('NFKD').replace(/\p{M}|\u00ad/gu, '').toLowerCase().replace(/\s/g, ' ');
  const block = (n) => { let e = n.parentElement; while (e !== box && getComputedStyle(e).display.startsWith('inline')) e = e.parentElement; return e; };
  let fresh = all.filter((c) => c.text && c.node.parentElement.checkVisibility({ visibilityProperty: true })).map((c) => c.node);
  if (known) { const at = fresh.indexOf(s.edge); if (at >= 0) fresh = dir > 0 ? fresh.slice(at + 1) : fresh.slice(0, at); }
  let previous = null;
  for (const n of fresh) {
    const b = block(n);
    if (b !== previous) { letters.push('\n'); places.push(null); previous = b; }
    let i = 0;
    for (const c of n.data) {
      for (const f of fold(c).split('')) { if (f === ' ' && letters[letters.length - 1] === ' ') continue; letters.push(f); places.push([n, i]); }
      i += c.length;
    }
  }
  const text = letters.join(''), wanted = [...query].map(fold).join('').replace(/ +/g, ' ');
  const at = dir > 0 ? text.indexOf(wanted) : text.lastIndexOf(wanted);
  if (at >= 0 && places[at]) { getSelection().collapse(...places[at]); delete window[KEY]; return answer({ hit: true }); }
  if (fresh.length) { s.edge = fresh[dir > 0 ? fresh.length - 1 : 0]; s.edgeText = s.edge.data; }
  return answer({ done: s.turned && (box.scrollTop - s.origin) * dir >= box.clientHeight });
})
