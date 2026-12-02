import { frameEpisode } from './artifactHelpers';
import type { FrameContrast } from './artifactHelpers';

/**
 * What an artifact frame may tell the shell, read from a message its own window posted (the caller checks
 * event.source). Only the known shape, numbers and phase are taken; anything else is not a frame message.
 */
export type FrameMessage = FrameContrast | { kind: 'size'; height: number } | { kind: 'script_error' };
export function parseFrameMessage(data: unknown): FrameMessage | null {
  const d = data as { type?: unknown; phase?: unknown; changed?: unknown; added?: unknown; cleared?: unknown; checked?: unknown; pending?: unknown; drained?: unknown; message?: unknown; light?: unknown; html?: unknown; removed?: unknown; gave_up?: unknown; height?: unknown } | null;
  const phase = d?.phase === 'late' ? 'late' : 'load';
  const count = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) && v >= 0 ? Math.floor(v) : 0);
  switch (d?.type) {
    case 'gormlin-artifact-size': return typeof d.height === 'number' && Number.isFinite(d.height) && d.height > 0 ? { kind: 'size', height: d.height } : null;
    case 'gormlin-artifact-error': return { kind: 'script_error' };
    case 'gormlin-artifact-page': return { kind: 'page', light: d.light === true, html: d.html === true, start: true, flips: 1 };
    case 'gormlin-artifact-sheet': return { kind: 'sheet', removed: count(d.removed), gaveUp: d.gave_up === true };
    case 'gormlin-artifact-contrast-error': return { kind: 'failed', phase, message: String(d.message ?? '').slice(0, 200), causeClass: '' };
    case 'gormlin-artifact-contrast':
      if (typeof d.changed !== 'number' || typeof d.checked !== 'number') return null;
      return { kind: 'lifted', phase, changed: count(d.changed), checked: count(d.checked), added: typeof d.added === 'number' ? count(d.added) : count(d.changed), cleared: count(d.cleared),
        pending: count(d.pending), drained: d.drained === true, episode: { start: true, reports: 1 } };
    default: return null;
  }
}

/** Where a gated message goes: the frame's height and page chrome, the script-error note, and the log (artifactFrameContrast). */
export interface FrameGateSink { size(height: number): void; page(light: boolean): void; scriptError(): void; log(report: FrameContrast): void }
export interface FrameGateClock { now(): number; later(run: () => void, ms: number): unknown; cancel(handle: unknown): void; frame(run: () => void): unknown }
const realClock: FrameGateClock = { now: () => performance.now(), later: (run, ms) => setTimeout(run, ms), cancel: (h) => { clearTimeout(h as ReturnType<typeof setTimeout>); },
  frame: (run) => (typeof requestAnimationFrame === 'function' ? requestAnimationFrame(() => { run(); }) : setTimeout(run, 16)) };

/** Messages one frame may send per second; past it they are dropped (the real page sends well under 100). */
export const FRAME_MESSAGE_BUDGET = 200;
/** The page chrome changes at most once a second; a lift or pending report past the first ten in a second is counted, not logged. */
export const PAGE_RESTYLE_MS = 1000;
export const LIFT_LINES_PER_S = 10;
/** Distinct contrast-check failure classes logged as ERROR per frame; the frame's own script sends one. */
export const ERROR_CLASSES = 3;
const EPISODE_MS = 10_000;

/** The class of a contrast-check failure (the error's name, else page_error) and its message with numbers and spacing normalized. */
export function failureClass(message: string): { causeClass: string; message: string } {
  const name = /^\s*([A-Za-z][\w$]{0,39}):/.exec(message)?.[1];
  return { causeClass: name ?? 'page_error', message: message.replace(/\d+/g, '#').replace(/\s+/g, ' ').trim().slice(0, 160) };
}

/**
 * One artifact frame's gate between what its page posts and what the shell does and logs (jeff:215: a page must not be
 * able to flood the log or the layout). Past FRAME_MESSAGE_BUDGET messages in a second the rest are dropped, with one
 * WARN per flood (artifact.frame_messages_dropped, naming the frame). The page chrome changes only when the page's
 * light state really changes, at most once per PAGE_RESTYLE_MS (the first change of an episode is INFO, later ones DEBUG
 * with how many flips they cover). A contrast-check failure is one ERROR per class per frame; a page script error is
 * reported once; the sheet-removed reports must follow the frame protocol (removed 1, 2, then 3 with gave_up, then
 * nothing); lift reports must count up and are logged at most LIFT_LINES_PER_S a second; heights are applied once per
 * animation frame (the latest wins). Whatever else is dropped or held back is counted and summed in one DEBUG line a second
 * (artifact.frame_messages).
 */
export function createFrameGate(frame: string, sink: FrameGateSink, clock: FrameGateClock = realClock): { accept(message: FrameMessage): void; dispose(): void } {
  const counts: Record<string, number> = {};
  let summary: unknown = null; let disposed = false;
  const flush = (): void => {
    summary = null; const keys = Object.keys(counts); if (!keys.length) return;
    const report: Record<string, number> = {}; for (const k of keys) { report[k] = counts[k]; delete counts[k]; }
    sink.log({ kind: 'gate', level: 'debug', event: 'artifact.frame_messages', cause: 'page_messages_held_back', frame, counts: report });
  };
  const count = (key: string, n = 1): void => { counts[key] = (counts[key] ?? 0) + n; if (summary === null && !disposed) summary = clock.later(flush, 1000); };
  // The budget, per one-second window.
  let windowStart = -Infinity; let inWindow = 0; let lastDrop = -Infinity;
  const admit = (now: number): boolean => {
    if (now - windowStart >= 1000) { windowStart = now; inWindow = 0; }
    inWindow += 1; if (inWindow <= FRAME_MESSAGE_BUDGET) return true;
    const flood = now - lastDrop >= EPISODE_MS; lastDrop = now;
    if (flood) sink.log({ kind: 'gate', level: 'warn', event: 'artifact.frame_messages_dropped', cause: 'page_message_budget_exceeded', frame, counts: { budget_per_s: FRAME_MESSAGE_BUDGET } });
    count('dropped'); return false;
  };
  // Page chrome: wanted (latest the page said) versus shown.
  let want = { light: false, html: false }; let shown = { light: false, html: false }; let flips = 0; let lastApply = -Infinity; let lastPageLog = -Infinity; let pageTimer: unknown = null;
  const apply = (): void => {
    pageTimer = null; if (disposed) return;
    if (want.light === shown.light && want.html === shown.html) { if (flips) count('page_flips_cancelled', flips); flips = 0; return; }
    const now = clock.now(); lastApply = now; const start = now - lastPageLog >= EPISODE_MS; lastPageLog = now;
    if (want.light !== shown.light) sink.page(want.light);
    shown = want; sink.log({ kind: 'page', light: shown.light, html: shown.html, start, flips }); flips = 0;
  };
  const page = (light: boolean, html: boolean, now: number): void => {
    if (light === want.light && html === want.html) { count('page_repeat'); return; }
    want = { light, html }; flips += 1;
    if (pageTimer !== null) return;
    const wait = PAGE_RESTYLE_MS - (now - lastApply);
    if (wait <= 0) apply(); else pageTimer = clock.later(apply, wait);
  };
  let sheetSeen = 0; let sheetDone = false; const classes = new Set<string>(); let scriptSeen = false;
  let lastChanged = 0; const episode = { last: -Infinity, reports: 0 }; let liftWindow = -Infinity; let liftLines = 0;
  let height = 0; let sizeTick: unknown = null;
  return {
    accept(message: FrameMessage): void {
      if (disposed) return;
      const now = clock.now(); if (!admit(now)) return;
      switch (message.kind) {
        case 'size':
          height = message.height;
          // Only the latest height in an animation frame is applied; nothing is lost, so nothing is counted.
          if (sizeTick === null) sizeTick = clock.frame(() => { sizeTick = null; if (!disposed) sink.size(height); });
          return;
        case 'script_error': if (scriptSeen) { count('script_error_repeat'); return; } scriptSeen = true; sink.scriptError(); return;
        case 'page': page(message.light, message.html, now); return;
        case 'sheet':
          if (sheetDone || message.removed !== sheetSeen + 1 || message.gaveUp !== (message.removed === 3)) { count('sheet_off_protocol'); return; }
          sheetSeen = message.removed; sheetDone = message.gaveUp; sink.log(message); return;
        case 'failed': {
          const f = failureClass(message.message);
          if (classes.has(f.causeClass) || classes.size >= ERROR_CLASSES) { count('error_repeat'); return; }
          classes.add(f.causeClass); sink.log({ ...message, ...f }); return;
        }
        case 'lifted': {
          if (message.changed < lastChanged) { count('lifted_off_protocol'); return; }
          const added = Math.min(message.added, message.changed - lastChanged); lastChanged = message.changed;
          if (!added && !message.cleared && !message.pending && !message.drained) { count('lifted_empty'); return; }
          const report = { ...message, added };
          if (added > 0 || report.pending > 0 || report.drained || report.cleared === 0) report.episode = frameEpisode(episode, now);
          if (!report.episode.start) {
            if (now - liftWindow >= 1000) { liftWindow = now; liftLines = 0; }
            liftLines += 1; if (liftLines > LIFT_LINES_PER_S) { count('lift_lines_held'); return; }
          }
          sink.log(report); return;
        }
        default: return;
      }
    },
    dispose(): void {
      if (disposed) return; disposed = true;
      for (const handle of [summary, pageTimer]) if (handle !== null) clock.cancel(handle);
      flush();
    },
  };
}
