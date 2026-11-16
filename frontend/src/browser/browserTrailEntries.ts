import type { BrowserViewState } from './browserControl';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { browserAnswerSources } from './browserAnswerSources';

export type TrailKind = 'page' | 'ask' | 'agent';
export interface TrailEntry {
  readonly id: string; readonly kind: TrailKind; readonly title: string; readonly meta: string; readonly url?: string;
  readonly answerId?: string; readonly timestamp: string | null; readonly active: boolean; readonly sequence: number;
  /** A page an agent visited while it held the browser: its agent and operation. */
  readonly agentId?: string; readonly operationId?: string;
  /** An agent row's visits, newest first. */
  readonly pages?: readonly TrailEntry[];
}

/** The time of day for a visit made today; the date and time for an older one. Empty when not observed. */
export function timeLabel(value: string | null): string {
  if (value === null) return '';
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return '';
  return date.toDateString() === new Date().toDateString()
    ? date.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
    : date.toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
}
function hostLabel(url: string): string {
  try { return new URL(url).host || url; } catch { return url; }
}
function meaningfulTitle(title: string, url: string): string {
  const trimmed = title.trim();
  return trimmed !== '' && trimmed !== url ? trimmed : '';
}

/**
 * The trail, newest first: one row per page visit and per question asked, and one agent row for each unbroken
 * stretch of visits one agent operation made on its own (the host attributes each visit to the agent holding the
 * browser). An agent row keeps its visits, so each one can still be opened or removed.
 */
export function trailEntries(state: BrowserViewState, answer: BrowserAnswerState | null | undefined, agentLabel: (id: string | undefined) => string | undefined): TrailEntry[] {
  const answerSelected = answer?.activeAnswerId !== null && answer?.activeAnswerId !== undefined;
  const seenPageIDs = new Set<string>();
  const pages: TrailEntry[] = state.history.filter((page) => {
    if (seenPageIDs.has(page.id)) return false;
    seenPageIDs.add(page.id);
    return true;
  }).map((page, index) => ({
    id: `page:${page.id}`, kind: 'page' as const, title: meaningfulTitle(page.title, page.url) || page.url,
    meta: [hostLabel(page.url), timeLabel(page.observed_at)].filter((part) => part !== '').join(' · '),
    url: page.url, timestamp: page.observed_at, active: false, sequence: index,
    agentId: page.standing_agent_id || undefined, operationId: page.operation_id || undefined,
  }));
  const asks: TrailEntry[] = (answer?.tabs ?? []).map((item, index) => {
    const prompt = item.prompt !== '' ? item.prompt : (item.answerId === answer?.answerId ? answer?.prompt ?? '' : '');
    const sources = browserAnswerSources(item.text).length;
    const timestamp = item.createdAt !== '' ? item.createdAt : null;
    return {
      id: `ask:${item.answerId}`, kind: 'ask' as const, title: prompt || 'Question',
      meta: [item.authorLabel, timeLabel(timestamp), sources > 0 ? `${sources} ${sources === 1 ? 'source' : 'sources'}` : ''].filter((part) => part !== '').join(' · '),
      answerId: item.answerId, timestamp, active: answer?.activeAnswerId === item.answerId, sequence: pages.length + index,
    };
  });
  const sorted = [...pages, ...asks].sort((left, right) => {
    if (left.timestamp !== null && right.timestamp !== null) {
      const delta = Date.parse(right.timestamp) - Date.parse(left.timestamp);
      if (!Number.isNaN(delta) && delta !== 0) return delta;
    }
    if (left.timestamp !== null && right.timestamp === null) return -1;
    if (left.timestamp === null && right.timestamp !== null) return 1;
    return left.sequence - right.sequence;
  });
  // The page the browser is on is marked once: its newest visit.
  let activePageAssigned = false;
  const marked = sorted.map((entry) => {
    if (entry.kind !== 'page' || answerSelected || activePageAssigned || entry.url !== state.url) return entry;
    activePageAssigned = true;
    return { ...entry, active: true };
  });
  const folded: { entry: TrailEntry; pages: TrailEntry[] }[] = [];
  for (const entry of marked) {
    const last = folded[folded.length - 1];
    if (entry.kind === 'page' && entry.operationId !== undefined && last?.entry.kind === 'agent' && last.entry.operationId === entry.operationId) { last.pages.push(entry); continue; }
    folded.push(entry.kind === 'page' && entry.operationId !== undefined
      ? { entry: { ...entry, id: `agent:${entry.id}`, kind: 'agent' }, pages: [entry] } : { entry, pages: [] });
  }
  return folded.map(({ entry, pages: visits }) => {
    if (entry.kind !== 'agent') return entry;
    const first = visits[visits.length - 1];
    const name = agentLabel(entry.agentId) ?? 'An agent';
    // Named by its operation and first visit, so the row keeps its identity (and an open list) as the agent goes on.
    return { ...entry, id: `agent:${entry.operationId}:${first.id}`, title: `${name} browsed ${visits.length} ${visits.length === 1 ? 'page' : 'pages'}`,
      meta: [hostLabel(first.url ?? ''), timeLabel(first.timestamp)].filter((part) => part !== '').join(' · '),
      url: undefined, active: visits.some((visit) => visit.active), pages: visits };
  });
}
