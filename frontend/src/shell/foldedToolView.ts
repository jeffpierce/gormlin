// Presentation only. The provider sees one definition per family (DESIGN 6.7),
// so a call arrives as family + action. The operator-facing sentences in
// toolResultFacts.ts were written per operation; this maps a folded call back
// to the operation it is, so the row reads the same as before the fold.
type Row = Record<string, unknown>;

const viaPrefix = (action: string, prefix: string, name: string): { name: string; action: string } | null =>
  action.startsWith(prefix) ? { name, action: action.slice(prefix.length) } : null;

const fixed: Record<string, Record<string, { name: string; action?: string }>> = {
  introspect: {
    recent_actions: { name: 'recent_actions', action: 'list' }, recent_action_detail: { name: 'recent_actions', action: 'detail' },
    clock: { name: 'clock' }, list_models: { name: 'provider_models', action: 'list' },
    skill_list: { name: 'skill', action: 'list' }, skill_load: { name: 'skill', action: 'load' },
    compact_controlled: { name: 'context_compact', action: 'controlled' }, compact_summarize: { name: 'context_compact', action: 'summarize' },
  },
  browser: { fetch_page: { name: 'web_fetch' } },
  dag: { task_hold: { name: 'dag_hold' }, review_publish: { name: 'review', action: 'publish' }, review_show: { name: 'review', action: 'show' }, run_artifacts_publish: { name: 'run_artifacts', action: 'publish' } },
  jobs: { spawn_status: { name: 'subagent', action: 'status' }, spawn_cancel: { name: 'subagent', action: 'cancel' } },
  agents: { list: { name: 'standing_agent', action: 'list' }, get: { name: 'standing_agent', action: 'get' }, retired: { name: 'standing_agent', action: 'retired' },
    save: { name: 'standing_agent', action: 'save' }, retire: { name: 'standing_agent', action: 'retire' }, restore: { name: 'standing_agent', action: 'restore' } },
};

function parse(raw: unknown): Row | null {
  if (typeof raw === 'object' && raw !== null && !Array.isArray(raw)) return raw as Row;
  if (typeof raw !== 'string') return null;
  try { const value: unknown = JSON.parse(raw); return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Row : null; } catch { return null; }
}

/** The legacy operation a folded call is, with its arguments' action restored; unfolded calls come back unchanged. */
export function unfoldToolView(name: string, rawArguments: unknown): { name: string; rawArguments: unknown } {
  const args = parse(rawArguments);
  const action = typeof args?.action === 'string' ? args.action : '';
  let target: { name: string; action?: string } | null = null;
  if (name === 'spawn_agent') target = { name: 'subagent', action: 'spawn' };
  else if (fixed[name]?.[action] !== undefined) target = fixed[name][action];
  else if (name === 'browser') target = viaPrefix(action, 'webmcp_', 'webmcp');
  else if (name === 'dag') target = viaPrefix(action, 'worker_', 'worker_recovery');
  else if (name === 'jobs') target = viaPrefix(action, 'worker_', 'worker_control') ?? viaPrefix(action, 'goal_', 'goals');
  else if (name === 'agents') target = viaPrefix(action, 'schedule_', 'schedule') ?? viaPrefix(action, 'conversation_', 'conversations');
  if (target === null) return { name, rawArguments };
  const next: Row = { ...(args ?? {}) };
  if (target.action !== undefined) next.action = target.action; else delete next.action;
  return { name: target.name, rawArguments: next };
}
