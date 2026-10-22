import { Schema } from './schemaNames';

export type ClipboardAction = 'copy_image' | 'copy_text';
export interface ClipboardResultInput {
  readonly request_id: string;
  readonly action: ClipboardAction;
  readonly outcome: 'ok' | 'failed';
  readonly cause?: string;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** Acknowledges one operator-initiated shell clipboard action to the host. */
export function clipboardRequests(request: Request) {
  return {
    async clipboardResult(input: ClipboardResultInput): Promise<void> {
      const payload = {
        request_id: input.request_id,
        action: input.action,
        outcome: input.outcome,
        ...(input.cause ? { cause: input.cause.slice(0, 128) } : {}),
      };
      const reply = await request('command', Schema.ClipboardResult, payload, [Schema.ClipboardResult], 10_000);
      if (reply === null || typeof reply !== 'object' || Array.isArray(reply)) {
        throw new Error('The host did not acknowledge the clipboard result.');
      }
    },
  };
}
