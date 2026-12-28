// Find in page on a page whose own scroller holds only the rows near its visible part. Each call answers at once; the
// host (cmd/gormlin/browserfind_rows.go) calls it again until the page has drawn. op is one of
//   probe  is there such a scroller?
//   start  remember the scroller and where it stands
//   move   scroll on so that the last row read stands at the edge of the visible part; past the end, once, to the other end
//   read   once the rows are drawn: look for the text in those not read yet, and put the caret where it begins
//   back   put the row that stood at the top of the visible part there again; called until it stands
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
    // Rows get their real height only when they are drawn, so the same scroll place shows another row afterwards: the
    // place is kept as a row and how far below the top edge it stood.
    const top = edges(box).top, seen = texts.filter((c) => c.bottom > top), first = seen.find((c) => c.node.data.trim().length > 7) ?? seen[0];
    window[KEY] = { box, origin: box.scrollTop, first: first?.node.data, below: first ? first.top - top : 0, moved: 0, turned: false, edge: last?.node, edgeText: last?.node.data, drawn: '' };
    return answer({ partial: true });
  }
  const s = window[KEY];
  if (!s || !s.box.isConnected) return answer({ done: true });
  const { box } = s, view = edges(box);
  const scroll = (top) => box.scrollTo({ top, behavior: 'instant' });
  // How far the remembered row stands from its place; null when it is not drawn.
  const astray = (all) => {
    const by = all.filter((c) => c.text && c.node.data === s.first).map((c) => c.top - view.top - s.below);
    return by.length ? by.reduce((a, b) => (Math.abs(b) < Math.abs(a) ? b : a)) : null;
  };
  if (op === 'back') {
    const by = s.returning ? astray(contents(box)) : null;
    if (by !== null && Math.abs(by) < 1) { delete window[KEY]; return answer({}); }
    s.returning = true;
    scroll(by === null ? s.origin : box.scrollTop + by);
    return answer({ waiting: true });
  }
  if (op === 'drop') { delete window[KEY]; return answer({}); }
  // The last text read, where it stands now. A list may use one row's node again for another row, and may draw the same
  // row with new nodes; of several texts alike it is the first one on the way, so that nothing is passed over.
  const edge = () => {
    if (!s.edge) return null;
    if (box.contains(s.edge) && s.edge.data === s.edgeText) return s.edge;
    const alike = contents(box).filter((c) => c.text && c.node.data === s.edgeText);
    return alike.length ? alike[dir > 0 ? 0 : alike.length - 1].node : null;
  };
  if (op === 'move') {
    const before = box.scrollTop;
    let by = 0;
    const known = edge();
    if (known) { const r = known.parentElement.getBoundingClientRect(); by = dir > 0 ? r.top - view.top : r.bottom - view.bottom; }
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
  const by = astray(all);
  if (by !== null) { s.origin = box.scrollTop + by; s.round = s.turned; }
  const middle = (view.top + view.bottom) / 2, away = (n) => { const r = n.parentElement.getBoundingClientRect(); return Math.abs((r.top + r.bottom) / 2 - middle); };
  const caret = (n, i) => { getSelection().collapse(n, i); delete window[KEY]; return answer({ hit: true }); };
  if (s.found) {
    const again = all.filter((c) => c.text && c.node.data === s.found.data).map((c) => c.node).sort((a, b) => away(a) - away(b))[0];
    if (again) return caret(again, s.found.at);
    s.found = null;
  }
  // The new rows as one text: letters without case and accents, any space as one, a new line where a block ends.
  const letters = [], places = [];
  const fold = (c) => c.normalize('NFKD').replace(/\p{M}|\u00ad/gu, '').toLowerCase().replace(/\s/g, ' ');
  const block = (n) => { let e = n.parentElement; while (e !== box && getComputedStyle(e).display.startsWith('inline')) e = e.parentElement; return e; };
  let fresh = all.filter((c) => c.text && c.node.parentElement.checkVisibility({ visibilityProperty: true })).map((c) => c.node);
  const known = edge();
  if (known) { const at = fresh.indexOf(known); if (at >= 0) fresh = dir > 0 ? fresh.slice(at + 1) : fresh.slice(0, at); }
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
  if (at >= 0 && places[at]) {
    // The match goes to the middle before it is marked: a page that draws its rows anew when it scrolls would lose the mark.
    const [n, i] = places[at], letter = document.createRange();
    letter.setStart(n, i); letter.setEnd(n, i + 1);
    const r = letter.getBoundingClientRect(), before = box.scrollTop;
    scroll(before + (r.top + r.bottom) / 2 - middle);
    if (Math.abs(box.scrollTop - before) < 1) return caret(n, i);
    s.found = { data: n.data, at: i }; s.drawn = '';
    return answer({ waiting: true });
  }
  if (fresh.length) { s.edge = fresh[dir > 0 ? fresh.length - 1 : 0]; s.edgeText = s.edge.data; }
  // Once round: past the row the search began at. Its place in pixels is known only when it was drawn again.
  return answer({ done: Boolean(s.round) && (box.scrollTop - s.origin) * dir >= box.clientHeight });
})
