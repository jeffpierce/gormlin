// Find in page on a page whose own scroller holds only the rows near its visible part. Each call answers at once; the
// host (cmd/gormlin/browserfind_rows.go) calls it again until the page has drawn. op is one of
//   probe  is there such a scroller?
//   start  remember the scroller and where it stands
//   move   scroll on so that the last row read stands at the edge of the visible part; past the end, once, to the other end
//   read   once the rows are drawn: see that rows really came and went, then look for the text in those not read yet, and put the caret where it begins
//   back   put the row that stood at the top of the visible part there again; called until it stands
//   drop   forget it
(function (op, query, dir) {
  const KEY = Symbol.for('gormlin.find');
  const root = document.scrollingElement;
  const pictures = 'img,video,canvas,svg,iframe,object,embed,input,textarea,select,button';
  const edges = (box) => { const top = box === root ? 0 : box.getBoundingClientRect().top + box.clientTop; return { top, bottom: top + box.clientHeight }; };
  // Every text node with something in it and every picture, with its place on the screen. An empty spacer is neither.
  // pinned is what keeps its place while the box scrolls: a heading at the top, a message box at the bottom. It is no row.
  const contents = (box) => {
    const all = [], walk = document.createTreeWalker(box, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    let pin = null;
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      const text = n.nodeType === Node.TEXT_NODE;
      if (pin && !pin.contains(n)) pin = null;
      if (!pin && !text && /sticky|fixed/.test(getComputedStyle(n).position)) pin = n;
      if (text ? !/\S/.test(n.data) : !n.matches(pictures)) continue;
      const r = (text ? n.parentElement : n).getBoundingClientRect();
      if (r.height > 0) all.push({ node: n, text, pinned: pin !== null, top: r.top, bottom: r.bottom });
    }
    return all;
  };
  const rowTexts = (all) => all.filter((c) => c.text && !c.pinned);
  // The tallest stretch from top to bottom in which no row stands.
  const hole = (all, top, bottom) => {
    let widest = 0, at = top;
    for (const c of all.filter((c) => !c.pinned).sort((a, b) => a.top - b.top)) { if (c.top > at) widest = Math.max(widest, Math.min(c.top, bottom) - at); at = Math.max(at, c.bottom); if (at >= bottom) return widest; }
    return Math.max(widest, bottom - at);
  };
  // Where the box can stand: a reversed one counts from 0 down.
  const reversed = (box) => box !== root && /reverse/.test(getComputedStyle(box).flexDirection);
  const seenByPerson = (box) => {
    if (box === root) return true;
    const r = box.getBoundingClientRect(), left = Math.max(r.left, 0), right = Math.min(r.right, innerWidth), top = Math.max(r.top, 0), bottom = Math.min(r.bottom, innerHeight);
    return right - left > 50 && bottom - top > 50 && box.checkVisibility({ opacityProperty: true, visibilityProperty: true }) && box.contains(document.elementFromPoint((left + right) / 2, (top + bottom) / 2));
  };
  // The scrollers with a stretch higher than themselves in which nothing stands. Whether one of them really holds only
  // its near rows shows when it moves (read).
  const scrollers = () => {
    const found = [];
    for (const box of [root, ...document.querySelectorAll('*')]) {
      if (!box || box.clientHeight < 100 || box.scrollHeight <= 2 * box.clientHeight) continue;
      if (box === root ? /hidden|clip/.test(getComputedStyle(document.body).overflowY + getComputedStyle(root).overflowY) : !/auto|scroll/.test(getComputedStyle(box).overflowY)) continue;
      const start = edges(box).top - (reversed(box) ? box.scrollHeight - box.clientHeight + box.scrollTop : box.scrollTop);
      if (hole(contents(box), start, start + box.scrollHeight) > box.clientHeight) found.push(box);
    }
    return found.sort((a, b) => b.clientHeight * b.clientWidth - a.clientHeight * a.clientWidth);
  };
  const answer = (o) => JSON.stringify(o);
  if (op === 'probe') return answer({ partial: scrollers().some(seenByPerson) });
  if (op === 'start') {
    const all = scrollers(), box = all.find(seenByPerson);
    if (!box) return answer({ partial: false });
    const drawn = contents(box), texts = rowTexts(drawn), last = texts[dir > 0 ? texts.length - 1 : 0];
    // Rows get their real height only when they are drawn, so the same scroll place shows another row afterwards: the
    // place is kept as a row and how far below the top edge it stood.
    const top = edges(box).top, seen = texts.filter((c) => c.bottom > top), first = seen.find((c) => c.node.data.trim().length > 7) ?? seen[0];
    window[KEY] = { box, origin: box.scrollTop, first: first?.node.data, below: first ? first.top - top : 0, moved: 0, turned: false, before: 0, step: 0,
      limit: 1.25 * box.scrollHeight + box.clientHeight, // once round; a quarter more, for rows whose height was only estimated
      rows: new Map(texts.map((c) => [c.node, c.node.data])), swaps: false, ending: false, pinned: new Set(drawn.filter((c) => c.text && c.pinned).map((c) => c.node.data)), edge: last?.node, edgeText: last?.node.data, drawn: '' };
    // What this search does not read: another such pane, and the unloaded rows of a frame.
    const frames = [...document.querySelectorAll('iframe,frame')].some((f) => f.clientHeight >= 100 && f.checkVisibility());
    return answer({ partial: true, unread: all.length > 1 || frames });
  }
  const s = window[KEY];
  if (!s || !s.box.isConnected || s.box.clientHeight === 0) return answer({ done: true, unread: true }); // the page took it away
  const { box } = s, view = edges(box);
  const scroll = (top) => box.scrollTo({ top, behavior: 'instant' });
  // How far the remembered row stands from its place; null when it is not drawn.
  const astray = (all) => {
    const by = rowTexts(all).filter((c) => c.node.data === s.first).map((c) => c.top - view.top - s.below);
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
    const alike = rowTexts(contents(box)).filter((c) => c.node.data === s.edgeText);
    return alike.length ? alike[dir > 0 ? 0 : alike.length - 1].node : null;
  };
  if (op === 'move') {
    const before = box.scrollTop, far = box.scrollHeight - box.clientHeight, low = reversed(box) ? -far : 0;
    s.drawn = ''; s.ending = false;
    if (dir > 0 ? before >= low + far - 1 : before <= low + 1) {
      if (s.turned) return answer({ done: true });
      s.turned = s.ending = true; s.edge = null; s.before = before; s.step = 0;
      scroll(dir > 0 ? low : low + far);
      return answer({});
    }
    let by = 0;
    const known = edge();
    // Of a last row higher than the visible part only the end stays in it, so that the rows after it have to come.
    if (known) { const r = known.parentElement.getBoundingClientRect(), rest = 0.4 * box.clientHeight; by = dir > 0 ? Math.max(r.top, r.bottom - rest) - view.top : Math.min(r.bottom, r.top + rest) - view.bottom; }
    if (by * dir < 1) by = dir * 0.9 * box.clientHeight;
    s.before = before; s.step = Math.abs(by);
    scroll(before + by);
    return answer({});
  }
  // read: drawn is when the visible part is filled and nothing has moved since the call before.
  const all = contents(box), here = all.length + ':' + all.reduce((sum, c) => sum + c.top, 0) + ':' + (all[0]?.node.data ?? '');
  const settled = here === s.drawn, empty = hole(all, view.top, view.bottom) > box.clientHeight / 2;
  s.drawn = here;
  if (!settled) return answer({ waiting: true });
  if (!s.swaps) {
    // Rows that left the document, rows that came, and elements that now hold another row. A page that has everything in
    // it keeps them all.
    const now = new Map(rowTexts(all).map((c) => [c.node, c.node.data])), other = (a, b) => [...a].filter(([n, data]) => b.get(n) !== data).length;
    s.swaps = other(s.rows, now) + other(now, s.rows) > 2;
    if (!s.swaps && Math.abs(box.scrollTop - s.before) < 1) return answer({ done: true, unread: true }); // the page put its scroller back
    if (!s.swaps) return answer({ same: true, waiting: empty });
    s.rows = null;
  }
  if (empty) return answer({ waiting: true });
  if (s.ending) {
    // Rows that turn out higher than estimated move the end away from where the jump went.
    const far = box.scrollHeight - box.clientHeight, end = dir > 0 ? (reversed(box) ? -far : 0) : reversed(box) ? 0 : far;
    if (Math.abs(box.scrollTop - end) > 1) { s.drawn = ''; scroll(end); return answer({ waiting: true }); }
    s.ending = false;
  }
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
  const shown = all.filter((c) => c.text && c.node.parentElement.checkVisibility({ visibilityProperty: true })), known = edge(), at0 = known ? shown.findIndex((c) => c.node === known) : -1;
  const next = shown.filter((c, i) => (c.pinned ? !s.pinned.has(c.node.data) : at0 < 0 || (dir > 0 ? i > at0 : i < at0)));
  const fresh = next.map((c) => c.node), rows = rowTexts(next);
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
  // A list corrects its place when rows turn out higher than estimated, so it is the rows that show whether a step was one.
  if (s.step > 0 && !rows.length && (box.scrollTop - s.before) * dir < 1) return answer({ done: true, unread: true }); // the page put its scroller back
  s.moved += s.step;
  if (rows.length) { s.edge = rows[dir > 0 ? rows.length - 1 : 0].node; s.edgeText = s.edge.data; }
  for (const c of next) if (c.pinned) s.pinned.add(c.node.data);
  // Once round: past the row the search began at. Its place in pixels is known only when it was drawn again.
  if (s.moved > s.limit) return answer({ done: true, unread: true }); // a list without an end
  return answer({ done: Boolean(s.round) && (box.scrollTop - s.origin) * dir >= box.clientHeight });
})
