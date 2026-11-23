/**
 * Where the milliseconds of one tab open went. The journal notes the hydrate round trip and the follow-up
 * frame/choice/notice reads as they finish; the restore, recovery and open-on-select paths take the split when
 * the open is done and put it on their uiEvent, so a slow first paint can be attributed to resume, hydrate
 * or parts instead of one lump.
 */
export interface OpenTimings { readonly ms_resume: number; readonly ms_hydrate: number; readonly ms_parts: number }
type Mark = 'ms_hydrate' | 'ms_parts';
const marks = new Map<string, Partial<Record<Mark, number>>>();

/** A new open of this conversation starts from zero, so an old open's numbers never leak into it. */
export function beginOpenTimings(conversationId: string): void { marks.delete(conversationId); }

export function noteOpenTiming(conversationId: string, mark: Mark, ms: number): void {
  marks.set(conversationId, { ...marks.get(conversationId), [mark]: Math.round(ms) });
}

/** The split noted since beginOpenTimings; the caller supplies the resume round trip it measured itself. */
export function takeOpenTimings(conversationId: string, msResume: number): OpenTimings {
  const noted = marks.get(conversationId) ?? {};
  marks.delete(conversationId);
  return { ms_resume: Math.round(msResume), ms_hydrate: noted.ms_hydrate ?? 0, ms_parts: noted.ms_parts ?? 0 };
}
