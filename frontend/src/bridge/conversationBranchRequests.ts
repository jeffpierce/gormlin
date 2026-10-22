import type { ConversationMutationReply } from './conversationWire';

/** gormlin.conversation.branch.v1: copy committed history through one exchange into a new conversation. */
export const CONVERSATION_BRANCH = 'gormlin.conversation.branch.v1';

export interface BranchConversationRequest {
  readonly command_id?: string;
  readonly attachment_id: string;
  readonly expected_attachment_revision: number;
  readonly conversation_id: string;
  readonly expected_head_id: string;
  readonly expected_conversation_generation: number;
  /** Last copied exchange; 0 branches before the first message. */
  readonly through_generation: number;
  readonly title?: string;
  /** Edit and resend: non-text parts of the source message the composer cannot carry (recorded in the receipt). */
  readonly omitted_parts?: number;
}

/** What the branch carried over (seam.ConversationBranchReceipt). */
export interface ConversationBranchReceipt {
  readonly copied_exchanges: number;
  readonly copied_bytes: number;
  readonly model_choice_source: 'saved' | 'last_accepted' | 'none';
  readonly vendor_model_id?: string;
  readonly source_checkpoint_generation?: number;
  readonly omitted_parts?: number;
}

export interface ConversationBranchReply extends ConversationMutationReply {
  readonly branch?: ConversationBranchReceipt;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** The host copies a long history in one bounded transaction (up to 30 s). */
const BRANCH_DEADLINE_MS = 35_000;

function branchReceipt(value: unknown): ConversationBranchReceipt | undefined {
  if (typeof value !== 'object' || value === null) return undefined;
  const row = value as Record<string, unknown>;
  if (!Number.isSafeInteger(row.copied_exchanges) || !Number.isSafeInteger(row.copied_bytes)
    || !['saved', 'last_accepted', 'none'].includes(row.model_choice_source as string)) throw new Error(`Malformed ${CONVERSATION_BRANCH} receipt.`);
  return row as unknown as ConversationBranchReceipt;
}

export function conversationBranchRequests(request: Request) {
  return {
    conversationBranch: async (payload: BranchConversationRequest): Promise<ConversationBranchReply> => {
      if (!Number.isSafeInteger(payload.through_generation) || payload.through_generation < 0) throw new Error('Branch point must be a saved message.');
      const reply = await request('command', CONVERSATION_BRANCH, {
        command_id: payload.command_id ?? crypto.randomUUID(), attachment_id: payload.attachment_id,
        expected_attachment_revision: payload.expected_attachment_revision, conversation_id: payload.conversation_id,
        expected_head_id: payload.expected_head_id, expected_conversation_generation: payload.expected_conversation_generation,
        through_generation: payload.through_generation, ...(payload.title === undefined ? {} : { title: payload.title }),
        ...(payload.omitted_parts ? { omitted_parts: payload.omitted_parts } : {}),
      }, [CONVERSATION_BRANCH], BRANCH_DEADLINE_MS);
      if (typeof reply !== 'object' || reply === null || Array.isArray(reply)) throw new Error(`Malformed ${CONVERSATION_BRANCH} reply.`);
      const mutation = reply as ConversationBranchReply;
      return { ...mutation, branch: branchReceipt((reply as Record<string, unknown>).branch) };
    },
  };
}
