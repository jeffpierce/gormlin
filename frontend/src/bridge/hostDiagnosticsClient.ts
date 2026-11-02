import { SchemaHostDiagnostics } from './generated/hostDiagnostics.gen';
import type { HostDiagnosticsReply, HostDiagnosticsRequest } from './generated/hostDiagnostics.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface HostDiagnosticsClient {
  readonly hostDiagnostics: (options?: HostDiagnosticsRequest) => Promise<HostDiagnosticsReply>;
}

// The reply comes from Gormlin's own host and is typed by the generated wire
// layer (go run ./tools/wiregen). Go validates the request: an unknown section
// or a negative limit comes back as a typed bridge error.
export function hostDiagnosticsRequests(request: Request): HostDiagnosticsClient {
  return {
    async hostDiagnostics(options = {}) {
      return (await request('query', SchemaHostDiagnostics, { ...options }, [SchemaHostDiagnostics], 30_000)) as HostDiagnosticsReply;
    },
  };
}
