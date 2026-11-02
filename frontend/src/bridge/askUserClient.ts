import { SchemaAskUserAnswer, SchemaAskUserPending } from './generated/askUser.gen';
import type { Answer, PendingReply, Question, Reply } from './generated/askUser.gen';
import type { ClientRequest } from './clientRequests';

export type { Option as AskUserOption, Outcome as AskUserOutcome } from './generated/askUser.gen';
export type AskUserQuestion = Question;
export type AskUserAnswer = Answer;
export type AskUserReply = Reply;

export interface AskUserClient {
  askUserPending(): Promise<readonly AskUserQuestion[]>;
  answerAskUser(answer: AskUserAnswer): Promise<AskUserReply>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function askUserRequests(request: ClientRequest): AskUserClient {
  return {
    askUserPending: async () => ((await request('query', SchemaAskUserPending, {}, [SchemaAskUserPending])) as PendingReply).questions,
    async answerAskUser(answer) {
      const result = (await request('command', SchemaAskUserAnswer, { ...answer }, [SchemaAskUserAnswer])) as Reply;
      if (result.question_id !== answer.question_id || result.command_id !== answer.command_id || result.outcome !== answer.outcome) {
        throw new Error('The host answer did not match this question and command.');
      }
      return result;
    },
  };
}
