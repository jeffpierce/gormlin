import { SchemaShellZoom } from './generated/nativeZoom.gen';
import type { ShellZoomReply, ShellZoomRequest } from './generated/nativeZoom.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen). The host rejects a malformed request.
export function nativeZoomRequests(request: Request) {
  return {
    async shellZoom(input: ShellZoomRequest): Promise<ShellZoomReply> {
      return (await request('command', SchemaShellZoom, { ...input }, [SchemaShellZoom], 15_000)) as ShellZoomReply;
    },
  };
}
