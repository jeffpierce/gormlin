// The app's own window on the display: pictures of it (scrot, or ImageMagick's import), clicks
// into it (xdotool), and how far its picture moved since the one kept. An exact-effect approval
// card is host-only (internal/askuser/service.go: pending(remote) leaves exact questions out, and
// cmd/gormlin/remote_view_session.go marks the LAN viewer "phone"), so a witness of one must read
// and answer the app's real window, never the LAN viewer. The product has no CDP transport
// (internal/bridge/doc.go), so the window is pressed as a person presses it.
import fs from 'node:fs';
import { execFileSync } from 'node:child_process';
import { mac, sleep } from './lib.mjs';

const has = (cmd) => { try { execFileSync('sh', ['-c', `command -v ${cmd}`], { stdio: 'ignore' }); return true; } catch { return false; } };

export async function hostWindow(ctx, { panel = 680 } = {}) {
  if (mac) throw new Error("host-window: the app's own window is pressed with xdotool and pictured with scrot (Linux only)");
  const env = { ...process.env, DISPLAY: ctx.display };
  const xdo = (...args) => execFileSync('xdotool', args.map(String), { env, encoding: 'utf8' }).trim();
  const tool = has('scrot') ? 'scrot' : has('import') ? 'import' : null;
  const capture = (file) => {
    if (tool === null) throw new Error('host-window: no screen capture tool on PATH; install scrot (Ubuntu: sudo apt install scrot)');
    execFileSync(tool, tool === 'scrot' ? ['-o', file] : ['-window', 'root', file], { env, stdio: 'ignore' });
    return file;
  };
  const b64 = (file) => fs.readFileSync(file).toString('base64');
  // The pictures are read in the harness page (a page of this run, not the product's), as
  // hidden-screenshot.mjs reads a capture.
  await ctx.page.evaluate(() => {
    const load = async (data) => {
      const blob = await (await fetch(`data:image/png;base64,${data}`)).blob();
      const image = await createImageBitmap(blob);
      const canvas = new OffscreenCanvas(image.width, image.height).getContext('2d', { willReadFrequently: true });
      canvas.drawImage(image, 0, 0);
      return { width: image.width, height: image.height, data: canvas.getImageData(0, 0, image.width, image.height).data };
    };
    window.__hostPicture = { baseline: null };
    window.__hostKeep = async (data) => { window.__hostPicture.baseline = await load(data); return true; };
    // How much of the app's window moved since the kept picture (every 4th pixel of its rect). The
    // display around the window (1440x900 around the app's 1024x768, observed) never moves and
    // would cap the answer below the 0.75 that calls a card up. A modal dims the whole window at
    // once; a new transcript row moves only a part of it.
    window.__hostMoved = async (data, rect) => {
      const now = await load(data), was = window.__hostPicture.baseline;
      if (!was || was.width !== now.width || was.height !== now.height) return { moved: -1 };
      const x0 = Math.max(0, rect.x), y0 = Math.max(0, rect.y);
      const x1 = Math.min(now.width, rect.x + rect.width), y1 = Math.min(now.height, rect.y + rect.height);
      if (x1 <= x0 || y1 <= y0) return { moved: -1 };
      let moved = 0, total = 0;
      for (let y = y0; y < y1; y += 4) {
        for (let x = x0; x < x1; x += 4) {
          const i = (y * now.width + x) * 4;
          const d = Math.abs(now.data[i] - was.data[i]) + Math.abs(now.data[i + 1] - was.data[i + 1])
            + Math.abs(now.data[i + 2] - was.data[i + 2]);
          if (d >= 6) moved++;
          total++;
        }
      }
      return { moved: moved / total };
    };
    // The card's filled primary button: an accent run at least 120 wide and 40 to 80 tall. The
    // Send button (44 px) and a nav underline (2 px) are neither; a bright focus ring is too light.
    // The app's dark theme paints its filled buttons (60,53,203) (observed on the onboarding
    // Continue button), so the blue bound is 230, not 200.
    window.__hostPrimary = async (data, from, to) => {
      const shot = await load(data);
      const accent = (x, y) => {
        const i = (y * shot.width + x) * 4;
        const r = shot.data[i], g = shot.data[i + 1], b = shot.data[i + 2];
        return b > 90 && b < 230 && b - r > 45 && b - g > 45; // --color-action-primary-background
      };
      const runs = [];
      let top = -1;
      for (let y = 0; y <= shot.height; y++) {
        let n = 0;
        if (y < shot.height) for (let x = from; x <= to; x++) if (accent(x, y)) n++;
        if (n >= 20 && top < 0) top = y;
        else if (n < 20 && top >= 0) { runs.push([top, y - 1]); top = -1; }
      }
      const boxes = [];
      for (const [first, last] of runs) {
        const height = last - first + 1;
        if (height < 40 || height > 80) continue;
        let left = -1, right = -1, filled = 0;
        for (let x = from; x <= to; x++) {
          let n = 0;
          for (let y = first; y <= last; y++) if (accent(x, y)) n++;
          if (n >= height / 2) { if (left < 0) left = x; right = x; filled += n; }
        }
        if (left < 0) continue;
        const width = right - left + 1;
        if (width < 120) continue;
        boxes.push({ left, right, top: first, bottom: last, width, height, fill: Math.round((filled / (width * height)) * 100) });
      }
      return boxes;
    };
  });
  const win = { id: 0, x: 0, y: 0, width: 0, height: 0 };
  // The app's one window (its title comes from the shell bundle: "Gormlin").
  const find = () => {
    let listed = '';
    try { listed = xdo('search', '--onlyvisible', '--name', '^Gormlin$'); } catch { listed = ''; } // xdotool exits 1 when nothing matches
    const ids = listed.split('\n').filter(Boolean);
    if (ids.length === 0) throw new Error('host-window: no Gormlin window on the display');
    win.id = ids[0];
    const m = /X=(-?\d+)\s+Y=(-?\d+)\s+WIDTH=(\d+)\s+HEIGHT=(\d+)/.exec(xdo('getwindowgeometry', '--shell', win.id));
    if (!m) throw new Error(`host-window: no geometry for the Gormlin window ${win.id}`);
    const [, x, y, width, height] = m.map(Number);
    Object.assign(win, { x, y, width, height });
    return win;
  };
  const keep = async (file) => { await ctx.page.evaluate((data) => window.__hostKeep(data), b64(file)); };
  const moved = async (file) => (await ctx.page.evaluate(({ data, rect }) => window.__hostMoved(data, rect),
    { data: b64(file), rect: { x: win.x, y: win.y, width: win.width, height: win.height } })).moved;
  const cardUp = async (file) => (await moved(capture(file))) >= 0.75;
  // Two pictures in a row agree before a card is called up, so a repaint in flight is not one.
  const waitCard = async (file, ms = 60000) => {
    const end = Date.now() + ms;
    while (Date.now() < end) {
      if (await cardUp(file)) { await sleep(600); if (await cardUp(file)) return true; }
      await sleep(400);
    }
    return false;
  };
  // Candidate filled buttons on the card, lowest (nearest the actions row) first.
  const primary = async (file) => {
    const width = Math.min(panel, win.width - 32);
    const left = win.x + Math.round((win.width - width) / 2);
    const boxes = await ctx.page.evaluate(({ data, from, to }) => window.__hostPrimary(data, from, to),
      { data: b64(file), from: left + 2, to: left + width - 3 });
    return boxes.sort((a, b) => b.top - a.top);
  };
  const click = (x, y) => xdo('mousemove', Math.round(x), Math.round(y), 'click', '1');
  return { win, find, capture, keep, moved, cardUp, waitCard, primary, click, tool };
}
