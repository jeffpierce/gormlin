export const ASK_USER = {
  pending: 'gormlin.ask_user.pending.v1',
  answer: 'gormlin.ask_user.answer.v1',
} as const;

export interface AskUserOption {
  readonly label: string;
  readonly description?: string;
}
export interface AskUserQuestion {
  readonly question_id: string;
  readonly conversation_id: string;
  readonly operation_id: string;
  readonly tool_call_id: string;
  readonly question: string;
  readonly options: readonly AskUserOption[];
	readonly multiple: boolean;
	readonly freeform_only?: boolean;
	readonly secret?: boolean;
  readonly suggested_answer?: string;
  readonly created_at: string;
}
export type AskUserOutcome = 'selected' | 'typed' | 'dismissed' | 'interrupted';
export interface AskUserAnswer {
  readonly question_id: string;
  readonly command_id: string;
  readonly outcome: 'selected' | 'typed' | 'dismissed';
  readonly selected?: readonly number[];
  readonly text?: string;
}
export interface AskUserReply {
  readonly question_id: string;
  readonly command_id?: string;
  readonly outcome: AskUserOutcome;
  readonly selected?: readonly number[];
  readonly labels?: readonly string[];
  readonly text?: string;
}
export interface AskUserClient {
  askUserPending(): Promise<readonly AskUserQuestion[]>;
  answerAskUser(answer: AskUserAnswer): Promise<AskUserReply>;
}
