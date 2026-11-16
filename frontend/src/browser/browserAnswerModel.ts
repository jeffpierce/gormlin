import type { ComposerOperation } from '../shell/composerTypes';
import type { ShellMessage } from '../shell/transcriptModel';

export interface BrowserAskTarget {
  readonly conversationId: string;
  readonly agentId: string;
  readonly label: string;
}
export interface BrowserAnswerConversation {
  readonly conversationId: string;
  readonly standingAgentId: string;
  /** The agent's display name from the standing-agent roster, when the shell supplies it. */
  readonly agentName?: string;
  readonly title: string;
  readonly hydrated: boolean;
  readonly operations: readonly ComposerOperation[];
  readonly messages: readonly ShellMessage[];
}
export interface BrowserAnswerTab {
  readonly answerId: string;
  readonly tabId: string;
  readonly requestId: string;
  readonly conversationId: string;
  readonly operationId: string;
  readonly observedURL: string;
  readonly createdAt: string;
  readonly prompt: string;
  readonly authorLabel: string;
  readonly state: string;
  readonly text: string;
  readonly detail: string;
}
export interface BrowserAnswerRequest {
  readonly answerId: string;
  readonly requestId: string;
  readonly conversationId: string;
  readonly tabId: string;
  readonly observedURL: string;
  readonly prompt: string;
  readonly createdAt: string;
  readonly targetId: string;
  readonly generation: number;
}

// Live frames and cold transcript rows both carry this exact operation
// identity. Never use the latest assistant message from an unrelated turn.
export function answerContent(conversation: BrowserAnswerConversation | undefined, operationId: string, observedURL: string) {
  const exact = operationId === '' ? [] : (conversation?.messages ?? []).filter((row) =>
    row.chronology?.source === 'baseline' && row.chronology.operationId === operationId);
  const retained = operationId === '' ? [] : (conversation?.messages ?? []).filter((row) =>
    row.chronology?.source === 'retained' && row.chronology.groupId === `retained:${operationId}`);
  const rows = exact.length > 0 ? exact : retained;
  const textFor = (role: 'user' | 'assistant') => rows.filter((row) => row.role === role)
    .flatMap((row) => row.segments).filter((segment) => segment.kind === 'text').map((segment) => segment.text).join('\n\n');
  const input = textFor('user');
  const suffix = `\n\nObserved page URL: ${observedURL}`;
  const details = rows.filter((row) => row.role === 'assistant').flatMap((row) => row.segments).flatMap((segment) => {
    if (segment.kind !== 'tool-call') return [];
    if (segment.toolCall.kind === 'typed-error') return [segment.toolCall.message];
    if (segment.toolCall.kind === 'outcome') return [segment.toolCall.detail];
    return [];
  });
  return { text: textFor('assistant'), prompt: input.endsWith(suffix) ? input.slice(0, -suffix.length) : input,
    detail: details.join('\n'), createdAt: rows.find((row) => row.chronology?.createdAt)?.chronology?.createdAt ?? '' };
}
