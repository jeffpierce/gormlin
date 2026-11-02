import { SchemaConversationBranch } from './generated/conversationBranch.gen';
import type { BranchConversationCommand, ConversationAttachment, ConversationMutation } from './generated/conversationBranch.gen';

/** The branch receipt; the open conversation attachment is null when the host sends none (omitted on the wire). */
export type ConversationBranchReply = Omit<ConversationMutation, 'attachment'> & { readonly attachment: ConversationAttachment | null };

/** The host stamps command identity when the page sends none. */
export type BranchConversationRequest = Omit<BranchConversationCommand, 'command_id' | 'title' | 'omitted_parts'> & {
  readonly command_id?: string;
  readonly title?: string;
  /** Edit and resend: non-text parts of the source message the composer cannot carry (recorded in the receipt). */
  readonly omitted_parts?: number;
};

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** The host copies a long history in one bounded transaction (up to 30 s). */
const BRANCH_DEADLINE_MS = 35_000;

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationBranchRequests(request: Request) {
  return {
    conversationBranch: async (payload: BranchConversationRequest): Promise<ConversationBranchReply> => {
      if (!Number.isSafeInteger(payload.through_generation) || payload.through_generation < 0) throw new Error('Branch point must be a saved message.');
      const mutation = await request('command', SchemaConversationBranch, {
        command_id: payload.command_id ?? crypto.randomUUID(), attachment_id: payload.attachment_id,
        conversation_id: payload.conversation_id,
        expected_head_id: payload.expected_head_id, expected_conversation_generation: payload.expected_conversation_generation,
        through_generation: payload.through_generation, ...(payload.title === undefined ? {} : { title: payload.title }),
        ...(payload.omitted_parts ? { omitted_parts: payload.omitted_parts } : {}),
      }, [SchemaConversationBranch], BRANCH_DEADLINE_MS) as ConversationMutation;
      return { ...mutation, attachment: mutation.attachment ?? null };
    },
  };
}
