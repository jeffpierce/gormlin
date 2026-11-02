import { SchemaWebMCPConsentAnswer, SchemaWebMCPGrantForget, SchemaWebMCPInteractionAnswer, SchemaWebMCPState } from './generated/webmcp.gen';
import type { WebMCPConsentAnswer, WebMCPConsentReply, WebMCPGrantForget, WebMCPGrantForgetReply, WebMCPInteractionAnswer, WebMCPInteractionReply, WebMCPState } from './generated/webmcp.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface WebMCPClient {
  webmcpState(): Promise<WebMCPState>;
  answerWebMCPConsent(answer: WebMCPConsentAnswer): Promise<WebMCPConsentReply>;
  answerWebMCPInteraction(answer: WebMCPInteractionAnswer): Promise<WebMCPInteractionReply>;
  forgetWebMCPGrant(request: WebMCPGrantForget): Promise<WebMCPGrantForgetReply>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen). Page-authored text inside them (tool names,
// titles, descriptions) stays untrusted and is only ever rendered as text.
export function webmcpRequests(request: Request): WebMCPClient {
  return {
    webmcpState: async () => (await request('query', SchemaWebMCPState, {}, [SchemaWebMCPState])) as WebMCPState,
    answerWebMCPConsent: async (answer) => (await request('command', SchemaWebMCPConsentAnswer, { ...answer }, [SchemaWebMCPConsentAnswer])) as WebMCPConsentReply,
    answerWebMCPInteraction: async (answer) => (await request('command', SchemaWebMCPInteractionAnswer, { ...answer }, [SchemaWebMCPInteractionAnswer])) as WebMCPInteractionReply,
    forgetWebMCPGrant: async (forget) => (await request('command', SchemaWebMCPGrantForget, { ...forget }, [SchemaWebMCPGrantForget])) as WebMCPGrantForgetReply,
  };
}

/** A host refusal as the operator should read it: the code, the cause, a sentence. */
export interface WebMCPFailure { readonly code: string; readonly cause: string; readonly text: string }

// WebMCPError.Error() is "<code> cause=<cause>[: <detail>]" and rides in the bridge error message.
const causeOf = /\bcause=(\S+?)(?:: |$)/;
export function webmcpFailure(error: unknown): WebMCPFailure {
  const record = typeof error === 'object' && error !== null ? error as Record<string, unknown> : {};
  const code = typeof record.code === 'string' ? record.code : '';
  const message = typeof record.message === 'string' ? record.message : error instanceof Error ? error.message : '';
  const cause = causeOf.exec(message)?.[1] ?? '';
  const text = code === '' ? (message || 'The site tools host could not be reached.')
    : `${code}${cause === '' ? (message === '' ? '' : `: ${message}`) : ` (${cause})`}`;
  return { code, cause, text };
}
