import { childResultFinalReportContent } from '../bridge/childResultFinalReport';
import { resultBlocks } from '../shell/transcriptToolResultParsing';
import type { ToolResultBlock } from '../shell/transcriptToolResultTypes';
import type { ChildResultObservation } from '../bridge/generated/childResult.gen';
import type { ConversationCoordinate, DAGResultRef } from '../bridge/generated/dag.gen';
import { markdownLinePlainText } from './markdownLinePlainText';

/** `includeRun` reads the whole run (the saved-response detail); a row or preview needs only the final answer and leaves it off. */
export interface ChildResultTextTarget { readonly result: DAGResultRef; readonly child: ConversationCoordinate; readonly includeRun?: boolean }
export type ChildResultTextState = { readonly phase: 'idle' | 'queued' | 'reading' | 'ready' | 'error'; readonly texts?: readonly string[]; readonly previewTexts?: readonly string[]; readonly images?: readonly Extract<ToolResultBlock, { kind: 'image' }>[]; readonly error?: string };
export const childResultTextKey = ({ result, child, includeRun }: ChildResultTextTarget): string => JSON.stringify([
  result.result_id, result.receipt_id, result.outcome, result.source.kind, result.source.operation_id, result.source.receipt_id,
  result.source.decision_command_id ?? '', result.source.recovery_event_id ?? '',
  child.conversation_id, child.standing_agent_id, child.head_id, child.generation, includeRun === true,
]);

function assistantTexts(response: unknown): readonly string[] {
  if (typeof response !== 'object' || response === null || !('blocks' in response) || !Array.isArray(response.blocks)) return [];
  return response.blocks.flatMap((block: unknown) => typeof block === 'object' && block !== null && 'type' in block
    && block.type === 'text' && 'text' in block && typeof block.text === 'string' ? [block.text] : []);
}

// The host-qualified report content selects the final assistant response.
// Complete response text remains separate for the existing saved-response detail.
function finalAssistantTexts(observed: ChildResultObservation): readonly string[] {
  return assistantTexts(childResultFinalReportContent(observed));
}

function finalAssistantImages(observed: ChildResultObservation): readonly Extract<ToolResultBlock, { kind: 'image' }>[] {
  return resultBlocks(childResultFinalReportContent(observed)).filter((block): block is Extract<ToolResultBlock, { kind: 'image' }> => block.kind === 'image');
}

/** `markdown` is the source line (what copy-as-Markdown keeps); `text` is how the one-line cell reads it. */
export interface ResultLinePreview { readonly markdown: string; readonly text: string }

/** Lines inside a plain-text fence are literal output, not Markdown. */
function resultLinePreview(texts: readonly string[], literal: boolean): ResultLinePreview | undefined {
  for (const text of texts) {
    const trimmed = text.trim();
    if (/^[\[{]/.test(trimmed)) { try { JSON.parse(trimmed); continue; } catch { /* ordinary prose may start with a bracket */ } }
    const lines = text.split(/\r?\n/);
    for (let index = 0; index < lines.length; index++) {
      const line = lines[index].trim();
      const fence = literal ? null : line.match(/^(`{3,}|~{3,})\s*(.*)$/);
      if (fence) {
        let end = index + 1;
        while (end < lines.length && !new RegExp(`^${fence[1][0]}{${fence[1].length},}\\s*$`).test(lines[end].trim())) end++;
        if (['', 'plain', 'text', 'plaintext', 'console'].includes(fence[2].toLocaleLowerCase())) {
          const preview = resultLinePreview([lines.slice(index + 1, end).join('\n')], true);
          if (preview) return preview;
        }
        index = end; continue;
      }
      if (!line || /^[\[\]{}\s,]+$/.test(line)) continue;
      if (literal) return { markdown: line, text: line };
      const plain = markdownLinePlainText(line);
      if (plain) return { markdown: line.replace(/^#{1,6}\s+/, ''), text: plain };
    }
  }
  return undefined;
}

export const firstResultLinePreview = (texts: readonly string[]) => resultLinePreview(texts, false);
export const firstReadableResultLine = (texts: readonly string[]) => firstResultLinePreview(texts)?.markdown;

function validate(observed: ChildResultObservation, { result, child }: ChildResultTextTarget): void {
  const sameChild = (['conversation_id', 'standing_agent_id', 'head_id', 'generation'] as const).every((key) => observed.child[key] === child[key]);
  const sameSource = (['kind', 'operation_id', 'receipt_id', 'decision_command_id', 'recovery_event_id'] as const)
    .every((key) => observed.source[key] === result.source[key]);
  if (observed.result_id !== result.result_id || observed.receipt_id !== result.receipt_id
    || observed.outcome !== result.outcome || !sameChild || !sameSource) {
    throw new Error('The returned child result did not match this exact saved attempt. Refresh the run.');
  }
}

export class ChildResultTextEntry {
  readonly target: ChildResultTextTarget;
  readonly owner: ChildResultTextReader;
  state: ChildResultTextState = { phase: 'idle' };
  readonly listeners = new Set<() => void>();
  demand = 0;
  constructor(target: ChildResultTextTarget, owner: ChildResultTextReader) {
    this.target = target; this.owner = owner;
  }
  snapshot = (): ChildResultTextState => this.state;
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); this.owner.prune(); };
  };
  publish(state: ChildResultTextState): void { this.state = state; this.listeners.forEach((listener) => listener()); }
  retain = (): (() => void) => {
    this.demand++; this.owner.request(this);
    return () => { this.demand--; if (this.demand === 0 && this.state.phase === 'queued') this.publish({ phase: 'idle' }); };
  };
  retry = (): void => {
    if (this.state.phase !== 'error') return;
    this.publish({ phase: 'idle' }); this.owner.request(this);
  };
}

/** Two concurrent exact reads; no polling. Mounted consumers own active entries,
 * and at most 64 unmounted records are retained for later table/detail reuse. */
export class ChildResultTextReader {
  private readonly read: (id: string, includeRun: boolean) => Promise<ChildResultObservation>;
  private readonly entries = new Map<string, ChildResultTextEntry>();
  private readonly queue: ChildResultTextEntry[] = [];
  private reading = 0;
  constructor(read: (id: string, includeRun: boolean) => Promise<ChildResultObservation>) { this.read = read; }
  entry(target: ChildResultTextTarget): ChildResultTextEntry {
    const key = childResultTextKey(target), existing = this.entries.get(key);
    if (existing) { this.entries.delete(key); this.entries.set(key, existing); return existing; }
    const entry = new ChildResultTextEntry(target, this); this.entries.set(key, entry); return entry;
  }
  prune(): void {
    const idle = [...this.entries].filter(([, entry]) => entry.listeners.size === 0 && entry.demand === 0
      && !['queued', 'reading'].includes(entry.state.phase));
    for (const [key] of idle.slice(0, Math.max(0, idle.length - 64))) this.entries.delete(key);
  }
  request(entry: ChildResultTextEntry): void {
    if (entry.state.phase !== 'idle' || entry.demand === 0) return;
    entry.publish({ phase: 'queued' }); this.queue.push(entry); this.pump();
  }
  private pump(): void {
    while (this.reading < 2 && this.queue.length) {
      const entry = this.queue.shift()!;
      if (entry.state.phase !== 'queued' || entry.demand === 0) continue;
      this.reading++; entry.publish({ phase: 'reading' });
      void Promise.resolve().then(() => this.read(entry.target.result.result_id, entry.target.includeRun === true)).then((observed) => {
        validate(observed, entry.target); entry.publish({ phase: 'ready', texts: assistantTexts(observed.response), previewTexts: finalAssistantTexts(observed), images: finalAssistantImages(observed) });
      }).catch((cause: unknown) => entry.publish({ phase: 'error', error: typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The saved result could not be read.' }))
        .finally(() => { this.reading--; this.prune(); this.pump(); });
    }
  }
}
