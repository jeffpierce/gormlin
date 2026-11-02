import { SchemaClipboardResult } from './generated/clipboard.gen';
import type { ClipboardResultCommand, ClipboardResultReply } from './generated/clipboard.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** Acknowledges one operator-initiated shell clipboard action to the host. */
export function clipboardRequests(request: Request) {
  return {
    async clipboardResult(input: ClipboardResultCommand): Promise<ClipboardResultReply> {
      return (await request('command', SchemaClipboardResult, { ...input }, [SchemaClipboardResult], 10_000)) as ClipboardResultReply;
    },
  };
}
