import type { GoalStep } from '../bridge/generated/plan.gen';

const object = (value: unknown): Record<string, unknown> | null => {
  if (typeof value === 'string') {
    try { return object(JSON.parse(value)); } catch { return null; }
  }
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null;
};

/** The plan text a plan tool call carried, or null when the call is not a usable plan. */
export function planTextOf(args: unknown): string | null {
  const text = object(args)?.plan;
  return typeof text === 'string' && text.trim() !== '' ? text : null;
}

/** The structure a plan tool call declared: objective and ordered steps. */
export function planStructureOf(args: unknown): { readonly objective: string; readonly steps: readonly GoalStep[] } | null {
  const parsed = object(args);
  const steps = parsed?.steps;
  if (!parsed || typeof parsed.objective !== 'string' || !Array.isArray(steps)) return null;
  const out: GoalStep[] = [];
  for (const item of steps) {
    const row = object(item);
    if (!row || typeof row.text !== 'string') return null;
    const status = typeof row.status === 'string' && ['pending', 'in_progress', 'done'].includes(row.status) ? row.status as GoalStep['status'] : 'pending';
    out.push({ text: row.text, status });
  }
  return { objective: parsed.objective, steps: out };
}
