// Wire shapes for the WebMCP operator surface. The Go definitions are
// internal/seam/webmcp_operator.go; schema names there are authoritative.
export const WEBMCP = {
  state: 'gormlin.webmcp.state.v1',
  consentAnswer: 'gormlin.webmcp.consent.answer.v1',
  interactionAnswer: 'gormlin.webmcp.interaction.answer.v1',
  grantForget: 'gormlin.webmcp.grant.forget.v1',
} as const;

export type WebMCPToolKind = 'imperative' | 'declarative';
export type WebMCPRegistryState = 'none' | 'insecure' | 'ready' | 'degraded';
export type WebMCPGrant = 'ask' | 'allow' | 'allow_stale' | 'deny';
export type WebMCPDecision = 'allow_once' | 'allow_always' | 'deny';

export interface WebMCPAnnotations {
  readonly read_only: boolean;
  readonly untrusted_content: boolean;
  readonly consequential: boolean;
  readonly debugging: boolean;
}
export interface WebMCPConsentTool {
  readonly name: string;
  readonly title?: string;
  readonly description: string;
  readonly description_clipped: boolean;
  readonly kind: WebMCPToolKind;
  readonly annotations: WebMCPAnnotations;
  readonly autosubmit?: boolean;
  readonly digest: string;
}
export interface WebMCPPendingConsent {
  readonly consent_id: string;
  readonly operation_id: string;
  readonly conversation_id: string;
  readonly tool_call_id: string;
  readonly tab_id: string;
  readonly origin: string;
  readonly url: string;
  readonly page_title: string;
  readonly tool: WebMCPConsentTool;
  readonly input_preview: string;
  readonly input_preview_clipped: boolean;
  readonly input_bytes: number;
  readonly changed_fields: readonly string[];
  readonly always_offered: boolean;
  readonly created_at: string;
  readonly expires_at: string;
}
export interface WebMCPOpenInteraction {
  readonly interaction_id: string;
  readonly operation_id: string;
  readonly conversation_id: string;
  readonly tool_call_id: string;
  readonly tab_id: string;
  readonly origin: string;
  readonly tool: string;
  readonly opened_at: string;
  readonly expires_at: string;
}
export interface WebMCPSiteTool {
  readonly name: string;
  readonly title?: string;
  readonly kind: WebMCPToolKind;
  readonly annotations: WebMCPAnnotations;
  readonly autosubmit?: boolean;
  readonly digest: string;
  readonly grant: WebMCPGrant;
}
export interface WebMCPGrantView {
  readonly tool: string;
  readonly decision: 'allow' | 'deny';
  readonly digest: string;
  readonly decided_at: string;
  readonly hand_edited: boolean;
}
export interface WebMCPActiveTab {
  readonly tab_id: string;
  readonly origin?: string;
  readonly url: string;
  readonly registry_state: WebMCPRegistryState;
  readonly cause?: string;
  readonly tools: readonly WebMCPSiteTool[];
  readonly grants: readonly WebMCPGrantView[];
  readonly grants_overridden_by_gormlin_json: boolean;
}
export interface WebMCPState {
  readonly consents: readonly WebMCPPendingConsent[];
  readonly interactions: readonly WebMCPOpenInteraction[];
  readonly active: WebMCPActiveTab | null;
  readonly observed_at: string;
}
export interface WebMCPConsentAnswer { readonly consent_id: string; readonly command_id: string; readonly decision: WebMCPDecision }
export interface WebMCPInteractionAnswer { readonly interaction_id: string; readonly command_id: string; readonly decision: 'decline' }
export interface WebMCPGrantForget { readonly origin: string; readonly tool: string; readonly command_id: string }
export interface WebMCPConsentReply extends WebMCPConsentAnswer { readonly grant_written: boolean }
export type WebMCPInteractionReply = WebMCPInteractionAnswer;
export interface WebMCPGrantForgetReply extends WebMCPGrantForget { readonly outcome: 'removed' | 'overridden_by_gormlin_json' }

export interface WebMCPClient {
  webmcpState(): Promise<WebMCPState>;
  answerWebMCPConsent(answer: WebMCPConsentAnswer): Promise<WebMCPConsentReply>;
  answerWebMCPInteraction(answer: WebMCPInteractionAnswer): Promise<WebMCPInteractionReply>;
  forgetWebMCPGrant(request: WebMCPGrantForget): Promise<WebMCPGrantForgetReply>;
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
