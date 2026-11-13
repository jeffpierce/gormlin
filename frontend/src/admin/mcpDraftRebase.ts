/**
 * Puts unsaved MCP server edits on top of a newer saved list, one server at a
 * time. A row edited, added or removed here keeps that change; every other row
 * takes the newer saved value; a server saved elsewhere since (the Microsoft 365
 * sign-in, a gormlin.json edit) is added. The save replaces the whole list, so
 * this is what keeps another writer's servers from being dropped by it.
 */
export function rebaseDraft<T extends { readonly draftKey: string; readonly name: string }>(base: readonly T[], draft: readonly T[], next: readonly T[]): T[] {
  const same = (a: T, b: T) => JSON.stringify({ ...a, draftKey: '' }) === JSON.stringify({ ...b, draftKey: '' });
  const baseByKey = new Map(base.map((row) => [row.draftKey, row]));
  const nextByName = new Map(next.map((row) => [row.name, row]));
  const known = new Set([...base, ...draft].map((row) => row.name));
  const out: T[] = [];
  for (const row of draft) {
    const before = baseByKey.get(row.draftKey);
    const current = before === undefined ? undefined : nextByName.get(before.name);
    if (before === undefined) out.push(row);
    else if (same(row, before)) { if (current !== undefined) out.push(current); }
    else out.push(current === undefined ? row : { ...row, draftKey: current.draftKey });
  }
  return [...out, ...next.filter((row) => !known.has(row.name))];
}
