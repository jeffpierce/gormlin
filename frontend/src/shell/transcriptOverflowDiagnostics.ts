import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const OVERFLOW_TOLERANCE = 1;
const MAX_NODES = 1200;
const MAX_OFFENDERS = 8;
let lastReportedAt = 0;

function safeClassName(element: Element): string {
  return [...element.classList].slice(0, 3)
    .map((name) => name.replace(/[^a-zA-Z0-9_-]/g, '').slice(0, 24))
    .filter(Boolean).join('.');
}

function offenders(viewport: HTMLElement): { readonly description: string; readonly scanned: number } {
  const bounds = viewport.getBoundingClientRect();
  const root = viewport.firstElementChild;
  if (root === null) return { description: '', scanned: 0 };
  const candidates: { width: number; tag: string; classes: string }[] = [];
  const addCandidate = (element: Element) => {
    const rect = element.getBoundingClientRect();
    const excess = Math.max(rect.right - bounds.right, bounds.left - rect.left,
      element.scrollWidth - element.clientWidth, 0);
    if (excess > OVERFLOW_TOLERANCE) {
      candidates.push({ width: Math.round(excess), tag: element.tagName.toLowerCase().replace(/[^a-z0-9]/g, '').slice(0, 12), classes: safeClassName(element) });
    }
  };
  addCandidate(root);
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
  let scanned = 0;
  let node = walker.nextNode();
  while (node !== null && scanned < MAX_NODES) {
    const element = node as Element;
    scanned += 1;
    addCandidate(element);
    node = walker.nextNode();
  }
  return {
    description: candidates.sort((left, right) => right.width - left.width).slice(0, MAX_OFFENDERS)
      .map(({ width, tag, classes }) => `${tag}${classes ? `.${classes}` : ''}:${width}px`).join(','),
    scanned,
  };
}

/** Observe only real transcript x-overflow; emit one bounded geometry event per episode. */
export function observeTranscriptOverflow(viewport: HTMLElement): () => void {
  let reported = false;
  let frame = 0;
  const check = () => {
    frame = 0;
    const overflow = viewport.scrollWidth > viewport.clientWidth + OVERFLOW_TOLERANCE;
    if (!overflow) { reported = false; return; }
    if (reported) return;
    reported = true;
    const now = Date.now();
    if (now - lastReportedAt < 30_000) return;
    lastReportedAt = now;
    const measure = viewport.querySelector<HTMLElement>('.gormlinTranscript__measure');
    const measured = offenders(viewport);
    reportActiveUIEvent({ level: 'info', event: 'transcript.horizontal_overflow', surface: 'chat', fields: {
      viewport_client_width: viewport.clientWidth,
      viewport_scroll_width: viewport.scrollWidth,
      measure_client_width: measure?.clientWidth ?? 0,
      measure_scroll_width: measure?.scrollWidth ?? 0,
      scanned_nodes: measured.scanned,
      widest_elements: measured.description,
    } });
  };
  const schedule = () => { if (frame === 0) frame = requestAnimationFrame(check); };
  const resize = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(schedule);
  resize?.observe(viewport);
  if (viewport.firstElementChild !== null) resize?.observe(viewport.firstElementChild);
  const mutation = new MutationObserver(schedule);
  mutation.observe(viewport, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ['class', 'style'] });
  window.addEventListener('resize', schedule);
  schedule();
  return () => {
    if (frame !== 0) cancelAnimationFrame(frame);
    resize?.disconnect();
    mutation.disconnect();
    window.removeEventListener('resize', schedule);
  };
}
