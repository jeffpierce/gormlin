export interface ConversationSelectionSnapshot {
  readonly conversation_id: string | null;
  readonly revision: number;
  readonly updated_at: string | null;
}

export interface ConversationSelectionSetRequest {
  readonly command_id: string;
  readonly conversation_id: string;
  readonly attachment_id: string;
  readonly expected_attachment_revision: number;
  readonly expected_selection_revision: number;
}

export interface ConversationSelectionClient {
  readonly conversationSelectionRead: () => Promise<ConversationSelectionSnapshot>;
  readonly conversationSelectionSet: (request: ConversationSelectionSetRequest) => Promise<ConversationSelectionSnapshot>;
}

function validConversationId(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && value.length <= 128
    && /^[A-Za-z0-9:_-]+$/.test(value);
}

function validSnapshot(value: ConversationSelectionSnapshot): ConversationSelectionSnapshot {
  if (value === null || typeof value !== 'object' || !Number.isInteger(value.revision) || value.revision < 0
    || (value.conversation_id !== null && !validConversationId(value.conversation_id))
    || (value.updated_at !== null && typeof value.updated_at !== 'string')) {
    throw new Error('Host returned a malformed conversation selection.');
  }
  return value;
}

/** Durable host state is the authority; browser storage is intentionally absent. */
export async function readConversationSelection(client: ConversationSelectionClient): Promise<ConversationSelectionSnapshot | null> {
  return validSnapshot(await client.conversationSelectionRead());
}

export async function rememberConversationSelection(
  client: ConversationSelectionClient,
  request: ConversationSelectionSetRequest,
): Promise<ConversationSelectionSnapshot | null> {
  return validSnapshot(await client.conversationSelectionSet(request));
}

export function newConversationSelectionCommandID(): string {
  if (typeof globalThis.crypto?.randomUUID !== 'function') throw new Error('crypto.randomUUID is unavailable.');
  return globalThis.crypto.randomUUID();
}
