/**
 * The hint at the bar's right edge: the agent Enter will ask while typing, the
 * scheme of the page at rest, or the answer's generation time on an answer.
 */
export function barHint(input: { readonly editing: boolean; readonly agentLabel?: string; readonly url?: string; readonly answerCreatedAt?: string }): string {
  if (input.editing) return input.agentLabel ?? '';
  if (input.answerCreatedAt !== undefined) {
    const date = new Date(input.answerCreatedAt);
    return Number.isNaN(date.valueOf()) ? '' : `generated ${date.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}`;
  }
  try { return new URL(input.url ?? '').protocol.replace(/:$/, ''); } catch { return ''; }
}
