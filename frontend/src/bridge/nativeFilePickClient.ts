import { SchemaNativeFilePick } from './generated/nativeFilePick.gen';
import type { NativeFilePickCommand, NativeFilePickReply } from './generated/nativeFilePick.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export function nativeFilePickRequests(request: Request) {
  return {
    /**
     * Open the native OS file picker for one closed purpose. Never sends a
     * path in - only ever receives one the host itself resolved. A modal OS
     * dialog can sit open a long time, so this waits far longer than an
     * ordinary read before giving up. The host bounds the picker at ten minutes;
     * allow another minute for admission and delivery of its terminal reply.
     */
    async pickNativeFile(input: NativeFilePickCommand): Promise<NativeFilePickReply> {
      return (await request('command', SchemaNativeFilePick, { ...input }, [SchemaNativeFilePick], 660_000)) as NativeFilePickReply;
    },
  };
}
