type Row = Record<string, unknown>;

function object(value: unknown): Row | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Row : null;
}

function boundedText(value: unknown, limit: number): string {
  if (typeof value !== 'string') return '';
  const oneLine = value.replace(/\s+/g, ' ').trim();
  return oneLine.length <= limit ? oneLine : `${oneLine.slice(0, limit - 1)}…`;
}

function stateLabel(value: unknown): string {
  if (typeof value !== 'string' || value.trim() === '') return '';
  return value.replace(/_/g, ' ');
}

function naturalNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null;
}

function historyGoalFacts(history: Row): string[] {
  const state = stateLabel(history.goal_state);
  const revision = naturalNumber(history.goal_revision);
  return [state ? `goal ${state}` : '', revision !== null ? `revision ${revision}` : ''].filter(Boolean);
}

function historyRecordFacts(records: Row[]): string[] {
  const fragments = records.filter((record) => object(record.fragment) !== null);
  if (records.length !== 1 || fragments.length !== 1) {
    const count = records.length;
    return [`${count} ${count === 1 ? 'record' : 'records'}`,
      fragments.length ? `${fragments.length} ${fragments.length === 1 ? 'fragment' : 'fragments'}` : ''].filter(Boolean);
  }
  const record = records[0];
  const fragment = object(record.fragment)!;
  const offset = naturalNumber(fragment.offset_bytes);
  const next = naturalNumber(fragment.next_offset);
  const total = naturalNumber(record.total_bytes);
  const facts = ['1 record fragment'];
  if (offset !== null && next !== null && total !== null && offset <= next && next <= total) {
    facts.push(`bytes ${offset}→${next} of ${total}`);
  }
  if (record.record_changed === true) facts.push('changed record restarted');
  if (fragment.complete === true) facts.push('record complete');
  return facts;
}

function historySummary(history: Row): string {
  if (history.mode === 'catalog') {
    if (!Array.isArray(history.catalog)) return '';
    const count = history.catalog.length;
    const facts = [`Listed ${count} goal ${count === 1 ? 'selection' : 'selections'}`, 'no history read'];
    return facts.join(' · ');
  }
  if (history.mode === 'unavailable') return 'Goal unavailable · no history read';
  if (history.mode !== 'records' || !Array.isArray(history.records)) return '';
  const records = history.records.map(object);
  if (records.some((record) => record === null)) return '';
  const section = boundedText(stateLabel(history.section), 40);
  if (!section) return '';
  const facts = [`Read ${section} history`, ...historyRecordFacts(records as Row[]), ...historyGoalFacts(history)];
  if (typeof history.next_cursor === 'string' && history.next_cursor !== '') facts.push('more history');
  else if (history.complete === true) facts.push('history complete');
  return facts.join(' · ');
}

function readSummary(result: Row): string {
  const history = object(result.history);
  if (history) return historySummary(history);
  if (!Array.isArray(result.goals)) return '';
  const goals = result.goals.map(object);
  if (goals.some((goal) => goal === null)) return '';
  const entries = goals as Row[];
  const count = entries.length;
  const noun = count === 1 ? 'goal' : 'goals';
  if (count === 0) return 'Read 0 goals';

  if (count === 1) {
    const goal = entries[0];
    const state = stateLabel(goal.state);
    const progress = Array.isArray(goal.progress) ? goal.progress : null;
    const latest = progress && progress.length > 0 ? object(progress[0]) : null;
    const summary = boundedText(latest?.summary, 64);
    const facts = [state, summary ? `progress: ${summary}` : progress ? `${progress.length} progress updates` : ''];
    return `Read ${count} ${noun}${facts.some(Boolean) ? ` · ${facts.filter(Boolean).join(' · ')}` : ''}`;
  }

  const states = new Map<string, number>();
  for (const goal of entries) {
    const state = stateLabel(goal.state);
    if (state) states.set(state, (states.get(state) ?? 0) + 1);
  }
  const stateFact = [...states].map(([state, total]) => `${total} ${state}`).join(', ');
  return `Read ${count} ${noun}${stateFact ? ` · ${stateFact}` : ''}`;
}

const doneWords: Record<string, string> = {
  create: 'created', progress: 'progress recorded', revise: 'revised', block: 'marked blocked',
  complete: 'completed', pause: 'paused', resume: 'resumed', stop: 'stopped',
};

export function describeGoalToolResult(action: string, rawResult: string): string {
  if (rawResult.length > 128_000) return '';
  let parsed: unknown;
  try { parsed = JSON.parse(rawResult); } catch { return ''; }
  const result = object(parsed);
  if (!result) return '';
  if (action === 'read') return readSummary(result);

  const revision = typeof result.revision === 'number' && Number.isFinite(result.revision) ? result.revision : null;
  const state = stateLabel(result.state);
  if (revision === null || !state || typeof result.action !== 'string') return '';
  const done = doneWords[result.action] ?? `${stateLabel(result.action)} recorded`;
  const saved = `Goal ${done} · ${state} · revision ${revision}`;
  const failure = object(result.follow_up_failure);
  if (!failure) return saved;
  if (result.action === 'resume') {
    const cause = boundedText(failure.cause, 200);
    return cause ? `Resume saved. ${cause}` : 'Resume saved. The continuation needs attention.';
  }
  const code = boundedText(failure.code, 32);
  const cause = boundedText(failure.cause, 64);
  const detail = [code, cause].filter(Boolean).join(': ');
  return `Goal ${done}, but follow-up failed${detail ? ` (${detail})` : ''} · ${state} · revision ${revision}`;
}
