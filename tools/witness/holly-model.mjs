// Scripted model commands for the Holly comparison. All generated effects target
// the app's localhost mock or files created in the witness's scratch directory.
export function hollyAction(prompt, turn, definitions, text) {
  const command = /^HOLLY (route|legacy|held|refusal|retry|fs|lease)(?: (.*))?/m.exec(prompt);
  if (!command) return null;
  const [, mode, arg] = command;
  const called = (name) => turn.some(m => m.tool_calls?.some(c => c.function?.name === name));
  const withTool = (name, args) => definitions.some(t => t.function?.name === name)
    ? { name, args } : { name: 'tool_search', args: { query: 'select:' + name } };
  if (mode === 'fs' || mode === 'lease') {
    const root = arg.trim();
    const p = (name) => root + '/' + name;
    const steps = mode === 'lease' ? [{ action: 'write', path: p('lease.txt'), content: 'released\n' }] : [
      { action: 'write', path: p('other.txt'), content: 'before\n' },
      { action: 'edit', path: p('other.txt'), edits: [{ search: 'before', replace: 'after' }] },
      { action: 'move', source: p('other.txt'), destination: p('moved.txt') },
      { action: 'delete', path: p('moved.txt') },
    ];
    const index = turn.flatMap(m => m.tool_calls || []).filter(c => c.function?.name === 'fs').length;
    return index < steps.length ? withTool('fs', steps[index]) : null;
  }
  if (called('dag')) return null;
  if (mode === 'retry') {
    const [run_id, task_id] = arg.split(' ');
    return withTool('dag', { action: 'retry', run_id, task_id });
  }
  const task = (i, extra = {}) => ({
    key: 'task-' + i, title: 'Holly witness task ' + String(i).padStart(2, '0'),
    standing_agent_id: 'agent:prime:main', instructions: 'HOLLY_WORKER ' + i,
    depends_on: [], ...extra,
  });
  let args;
  if (mode === 'route' || mode === 'legacy') {
    // The mock publishes two real selectable model IDs so inheriting the
    // parent's route would give a different answer from applying the default.
    if (mode === 'route' && !called('introspect')) return withTool('introspect', { action: 'list_models', model: 'witness-worker' });
    const choice = turn.filter(m => m.role === 'tool').flatMap(m => {
      try { return JSON.parse(text(m)).accounts || []; } catch { return []; }
    }).flatMap(a => a.routes || []).flatMap(r => r.listing?.models || [])
      .flatMap(m => m.route_model_choices || []).find(c => c.vendor_model_id === 'witness-worker');
    if (mode === 'route' && !choice) return { error: 'witness-worker route choice missing' };
    args = { action: 'spec_submit', title: 'Holly forty ' + mode,
      tasks: Array.from({ length: 40 }, (_, i) => task(i + 1, { depends_on: i ? ['task-1'] : [] })),
      ...(choice ? { route_model: choice } : {}) };
  } else {
    args = { action: 'spec_submit', title: 'Holly ' + mode, tasks: [
      mode === 'held' ? task(1, { instructions: 'HOLLY_REJECT_REQUEST' }) :
        task(1, { effort: 'witness-invalid-effort' }),
      task(2, { depends_on: ['task-1'] }),
    ] };
  }
  return withTool('dag', args);
}
