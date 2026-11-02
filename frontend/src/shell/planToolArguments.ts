import type { TodoItem } from '../bridge/generated/plan.gen';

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

/** The whole list a todo tool call carried, or null when the arguments are not a list. */
export function todoItemsOf(args: unknown): readonly TodoItem[] | null {
  const items = object(args)?.items;
  if (!Array.isArray(items)) return null;
  const out: TodoItem[] = [];
  for (const item of items) {
    const row = object(item);
    if (!row || typeof row.text !== 'string' || !['pending', 'in_progress', 'done'].includes(String(row.status))) return null;
    out.push({ text: row.text, status: row.status as TodoItem['status'] });
  }
  return out;
}
