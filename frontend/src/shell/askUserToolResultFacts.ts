type Reply = { readonly outcome: 'selected' | 'typed' | 'dismissed' | 'interrupted'; readonly labels?: unknown; readonly selected?: unknown };

/** internal/askuser.Reply has no schema field. Qualify its host question and
 * answer identities, including interruption's intentionally absent command. */
function reply(raw: string | undefined): Reply | null {
  if (!raw || raw.length > 128_000) return null;
  try {
    const value: unknown = JSON.parse(raw);
    if (typeof value !== 'object' || value === null || Array.isArray(value)) return null;
    const row = value as Record<string, unknown>;
    if (typeof row.question_id !== 'string' || row.question_id === '' || typeof row.outcome !== 'string'
      || !['selected', 'typed', 'dismissed', 'interrupted'].includes(row.outcome)) return null;
    if (row.outcome !== 'interrupted' && (typeof row.command_id !== 'string' || row.command_id === '')) return null;
    return row as unknown as Reply;
  } catch { return null; }
}

export function describeAskUserAction(rawResult?: string): string {
  const outcome = reply(rawResult)?.outcome;
  return outcome === 'selected' || outcome === 'typed' ? 'Answered'
    : outcome === 'dismissed' || outcome === 'interrupted' ? 'Question' : 'Ask you a question';
}

export function describeAskUserResult(rawResult: string): string {
  const result = reply(rawResult);
  if (!result) return 'answer outcome not observed';
  if (result.outcome !== 'selected') return result.outcome;
  // Labels come from the actual host answer, never suggested text or request
  // options. A typed/secret answer body is never projected into the caption.
  if (!Array.isArray(result.labels) || !Array.isArray(result.selected) || result.labels.length < 1
    || result.labels.length > 4 || result.labels.length !== result.selected.length
    || !result.selected.every((index) => Number.isSafeInteger(index) && index >= 0)
    || !result.labels.every((label) => typeof label === 'string' && label.trim() !== '')) return 'selected';
  const labels = (result.labels as string[]).map((label) => label.replace(/\s+/g, ' ').trim()).join(', ');
  return Array.from(labels).length <= 72 ? labels : `${Array.from(labels).slice(0, 71).join('')}…`;
}
