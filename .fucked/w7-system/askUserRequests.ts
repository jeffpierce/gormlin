import { ASK_USER, type AskUserAnswer, type AskUserClient, type AskUserQuestion, type AskUserReply } from './askUserWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const object = (value: unknown): Record<string, unknown> | null => value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null;
const question = (value: unknown): AskUserQuestion => {
  const q = object(value);
  if (!q || typeof q.question_id !== 'string' || !q.question_id || typeof q.conversation_id !== 'string' ||
    typeof q.operation_id !== 'string' || typeof q.tool_call_id !== 'string' || typeof q.question !== 'string' ||
    typeof q.multiple !== 'boolean' || typeof q.created_at !== 'string' || !Array.isArray(q.options) ||
    (q.freeform_only === true ? q.options.length !== 0 : q.options.length < 2 || q.options.length > 4) ||
    (q.freeform_only !== undefined && typeof q.freeform_only !== 'boolean') ||
    (q.secret !== undefined && typeof q.secret !== 'boolean') ||
    q.options.some((item) => !object(item) || typeof object(item)?.label !== 'string')) {
    throw new Error('The host returned a malformed agent question.');
  }
  return q as unknown as AskUserQuestion;
};
const reply = (value: unknown): AskUserReply => {
  const r = object(value);
  if (!r || typeof r.question_id !== 'string' || !['selected', 'typed', 'dismissed', 'interrupted'].includes(String(r.outcome))) {
    throw new Error('The host returned a malformed question answer.');
  }
  return r as unknown as AskUserReply;
};
export function askUserRequests(request: Request): AskUserClient {
  return {
    askUserPending: () => request('query', ASK_USER.pending, {}, [ASK_USER.pending]).then((value) => {
      const payload = object(value);
      if (!payload || !Array.isArray(payload.questions)) throw new Error('The host question list is malformed.');
      return payload.questions.map(question);
    }),
    answerAskUser: (answer: AskUserAnswer) => request('command', ASK_USER.answer,
      { ...answer }, [ASK_USER.answer]).then((value) => {
      const result = reply(value);
      if (result.question_id !== answer.question_id || result.command_id !== answer.command_id || result.outcome !== answer.outcome) {
        throw new Error('The host answer did not match this question and command.');
      }
      return result;
    }),
  };
}
