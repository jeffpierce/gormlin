/* The context figure the composer strip shows: the current reading for this
 * conversation and model, else the last one it had, else nothing. While a turn
 * runs, or when a usage read fails, the host has no fresh reading; the strip
 * keeps the last figure instead of naming the gap. No runtime imports, so
 * node --test can load it directly. */

export interface ContextFigure {
  /** The used count, already shortened for the face ("12.3k"). */
  readonly tokens?: string | number;
  /** Percent of usable context, 0-100. */
  readonly percent?: number;
  /** True when the figure is the host's estimate rather than a measured count. */
  readonly estimated?: boolean;
  /** Host window_source for the face's window word. */
  readonly windowSource?: string;
  /** The hover text that explains this figure. */
  readonly tooltip?: string;
}

/** One remembered figure per conversation and model, for this window's session. */
export type ContextFigureMemory = Map<string, ContextFigure>;

/** The memory key: the conversation and the exact model choice (a different model's figure does not apply). */
export function contextFigureKey(conversationId: string | undefined, model: {
  readonly pool_id?: string | null; readonly account_id?: string | null; readonly vendor_model_id?: string | null;
} | undefined): string | undefined {
  if (!conversationId) return undefined;
  return [conversationId, model?.pool_id ?? '', model?.account_id ?? '', model?.vendor_model_id ?? ''].join('\u0000');
}

function hasFigure(figure: ContextFigure | undefined): figure is ContextFigure {
  return figure !== undefined && (figure.percent !== undefined || (figure.tokens !== undefined && String(figure.tokens).trim() !== ''));
}

/** Remembers a current figure and returns it; with none, returns the last one remembered for the key, or nothing. */
export function contextFigureToShow(memory: ContextFigureMemory, key: string | undefined, current: ContextFigure | undefined): ContextFigure | undefined {
  if (key === undefined) return hasFigure(current) ? current : undefined;
  if (hasFigure(current)) { memory.set(key, current); return current; }
  return memory.get(key);
}
