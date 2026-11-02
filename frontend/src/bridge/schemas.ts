import type { PalaceFaceState } from './requestPolicyWire';

/**
 * Flat wire shapes for the page<->host bridge (ADR-0003).
 *
 * transport.ts flattens the host string envelope into
 * {kind, schema_version, correlation_id, payload}. Names match the Go seams
 * and contracts/catalog/wire-contract.v1.md. No React dependencies.
 */
import type { OperationId, TraceId, CommandId, ConversationId, HeadId, ModelBindingId, CorrelationId } from './wireIds';
export type { OperationId, TraceId, CommandId, ConversationId, HeadId, ModelBindingId, CorrelationId } from './wireIds';
import { Schema } from './schemaNames';
import type { HostDiagnosticsReply, HostDiagnosticsRequest } from './hostDiagnosticsWire';
import { SchemaAskUserAnswer, SchemaAskUserPending } from './generated/askUser.gen';
import { SchemaComputerUse } from './generated/computerUse.gen';
import { SchemaMCPCatalog, SchemaMCPControl, SchemaMCPStatus } from './generated/mcpClient.gen';
import { SchemaNativeOrphanAbandon, SchemaOrphanInspect, SchemaOrphanRelease } from './generated/orphanRecovery.gen';
import { SchemaUIEvent } from './generated/uiEvent.gen';
import { SchemaPermissionGrants, SchemaPermissionRevoke } from './generated/security.gen';
import { WEBMCP } from './webmcpWire';
import { PLAN } from './planWire';
import { PROVIDER_TOPOLOGY_SCHEMA, type ProviderTopologyPayload } from './providerAdminWire';
import { ONBOARDING_API_KEY } from './onboardingAPIKeyWire';
import { ONBOARDING_LOCAL } from './onboardingLocalWire';
import { ONBOARDING_WORKSPACE } from './onboardingWorkspaceRequests';
import { SchemaConversationWorkspace as CONVERSATION_WORKSPACE } from './generated/conversationWorkspace.gen';
import { SchemaConversationSelection as CONVERSATION_SELECTION, SchemaAgentRoute as AGENT_ROUTE } from './generated/conversationContinuity.gen'; import { HEARTBEAT_CONTROL } from './heartbeatWire';
import { MODEL_READ, MODEL_REFRESH } from './providerModelsWire';
import type { HostBinding } from './hostBindingWire';
import type { ExpectedBinding } from './expectedBindingWire';
import type { UsageSummaryReply as UsageSummaryPayload } from '../usage/usageWire';
import type { BillingReportPage } from '../usage/billingWire';
import type { UsageHistoryReply as UsageHistoryPayload } from '../usage/usageHistoryWire';
import type { DAGHoldMutation } from './dagWire';
import type { LiveControlReply } from './liveControlWire';
import { SchemaPalaceIndexControl, SchemaPalaceIndexStart, SchemaPalaceIndexStatus, SchemaPalaceMemoryGet, SchemaPalaceMemoryMutate, SchemaPalaceMemoryQuery, SchemaPalaceSemanticEmbed, SchemaPalaceSemanticSearch } from './generated/palace.gen';
export { Schema, type SchemaValue } from './schemaNames';
/** Stable errors from the message, bridge and conversation seams. */
export type ErrorCode =
  | 'ERR-BINDING-MISSING' | 'ERR-BINDING-AMBIGUOUS' | 'ERR-MODEL-SELECTION-HOLD'
  | 'ERR-GENERATION-STALE' | 'ERR-CREDENTIAL-UNAVAILABLE' | 'ERR-CREDENTIAL-WRONG-LANE'
  | 'ERR-AUTH-REJECTED' | 'ERR-DISTRIBUTION-RESTRICTED' | 'ERR-ROUTE-UNAVAILABLE'
  | 'ERR-PROTOCOL-UNQUALIFIED' | 'ERR-PROVIDER-REJECTED' | 'ERR-RATE-LIMITED'
  | 'ERR-STREAM-TERMINAL-LOST' | 'ERR-CANCELLED' | 'ERR-UNSAFE-RETRY'
  | 'ERR-FALLBACK-NOT-ALLOWED' | 'ERR-COMMIT-CONFLICT'
  | 'ERR-BRIDGE-UNKNOWN-SCHEMA' | 'ERR-ADMISSION-QUEUE-FULL' | 'ERR-TEAMS-VALIDATION'
  | 'ERR-CONTEXT-SUMMARY-FAILED'
  | 'ERR-CONVERSATION-MISSING' | 'ERR-STANDING-ROUTE-STALE' | 'ERR-ATTACHMENT-STALE'
  | 'ERR-CATALOG-STALE' | 'ERR-CONVERSATION-ACTION-CONFLICT' | 'ERR-CONVERSATION-BUSY'
  | 'ERR-NATIVE-CATALOG-STALE' | 'ERR-NATIVE-CATALOG-UNAVAILABLE'
  | 'ERR-DAG-CONFLICT' | 'ERR-DAG-INVALID' | 'ERR-DAG-HELD';
// --- Shared sub-shapes ---
/** Absent capability is false, never inferred. */
export type ClientCapabilities = Readonly<Record<string, boolean>>;
/** Causal fields broken out by the Outer command section. */
export interface SendCausal {
  readonly causal_id: string; readonly parent_operation_id: string | null;
  readonly command_id: CommandId; readonly config_revision: string; readonly created_at: string;
}
/** Causal fields broken out by the Stream event section. */
export interface StreamCausal { readonly command_id: CommandId; readonly stream_id: string; readonly sequence: number }
/** Fallback for Acceptance/Terminal-result `causal`, which is named but not
 * broken down further in the sections read for this file. */
export type OpaqueCausal = Readonly<Record<string, unknown>>;
export type ExecutionMode = 'ordinary' | 'native_agent';
export interface SelectedBinding {
  readonly model_binding_id: ModelBindingId; readonly account_id: string; readonly route_instance_id: string;
  readonly route_type_id: string; readonly vendor_model_id: string | null; readonly execution_mode: ExecutionMode;
}
export interface ActualBinding extends SelectedBinding { readonly route_generation: number | null }
export type StreamEventType =
  | 'message.started' | 'content.delta' | 'reasoning.delta' | 'tool.started'
  | 'tool.progress' | 'tool.completed' | 'message.completed' | 'message.failed' | 'message.cancelled';
// Detailed deltas and diagnostic replies share the wire-detail definitions.
import type {
  ContentDeltaPayload, ReasoningDeltaPayload, ToolStartedPayload, ToolProgressPayload,
  ToolCompletedPayload, OpaqueLifecycleDelta, StreamDelta,
  TranscriptEntryWire, TranscriptLoadReplyPayload,
  MessageCancelReplyPayload, BridgeErrorPayload,
} from './schemas.wire-detail';
import type { ConversationAttachment, StandingRoute, SurfaceEndpoint } from './conversationWire';
import type { BrowserStatePayload } from './schemas.browser';
import type { NativeCatalogMutationReply, NativeCatalogOffer } from './nativeCatalogWire';
import type { DAGLogExportReceipt, DAGMutation, DAGSnapshot } from './dagWire';
import type { ShellZoomReply, ShellZoomRequest } from './nativeZoomWire';
export type { BrowserActor, BrowserAnswerReferencePayload, BrowserBookmarkPayload, BrowserHistoryEntryPayload, BrowserHistoryReadError, BrowserHistoryStatusPayload, BrowserHistoryWriteError, BrowserInputOwnerPayload, BrowserInputOwnerState, BrowserKeyboardShortcutPayload, BrowserNavigationOutcome, BrowserNavigationReceiptPayload, BrowserObservationPayload, BrowserSourceProgressPayload, BrowserStatePayload, BrowserTabPayload } from './schemas.browser';
export { parseStreamDelta } from './schemas.stream-delta';
export interface UnderlyingCauseWire {
  readonly source: string; readonly type: string; readonly message: string;
  readonly provider_status?: string; readonly provider_request_id?: string;
  readonly retry_after_ms?: number | null; readonly cause_chain?: readonly string[];
}
export interface TypedErrorWire {
  readonly code: ErrorCode;
  readonly phase: '' | 'validation' | 'routing' | 'credential' | 'transport' | 'provider'
    | 'stream' | 'commit' | 'cancellation' | 'reconciliation';
  readonly retryability: 'never' | 'safe_after_backoff' | 'explicit_policy_only' | 'reconcile_first' | 'cause_dependent';
  readonly fallback: 'never' | 'explicit_policy_only' | 'not_applicable';
  readonly resumption: 'none' | 'resume_existing' | 'reconcile_before_retry' | 'manual';
  readonly presentation: '' | 'user_action' | 'transient' | 'policy_hold' | 'operator_attention' | 'internal_diagnostic';
  readonly message: string; readonly underlying_cause: UnderlyingCauseWire;
}
export interface SendCommandPayload {
  readonly schema_version: typeof Schema.MessageSend; readonly command_id: CommandId;
  readonly operation_id: OperationId; readonly trace_id: TraceId; readonly causal: SendCausal;
  readonly standing_agent_id: string; readonly conversation_id: ConversationId;
  readonly conversation_head_id: HeadId; readonly expected_conversation_generation: number;
  readonly message_id: string; readonly message_generation: number;
  readonly model_binding_id: ModelBindingId; readonly execution_mode: ExecutionMode; readonly expected_binding: ExpectedBinding;
  readonly attachment_id?: string; readonly attachment_revision?: number;
  readonly input: unknown; readonly stream: boolean; readonly client_capabilities: ClientCapabilities;
}
export interface CancelCommandPayload { readonly target_operation_id: string }
export interface HostDiagnosticsQuery { readonly kind: 'query'; readonly schema_version: typeof Schema.HostDiagnostics; readonly correlation_id: CorrelationId; readonly payload: HostDiagnosticsRequest }
export interface UIEventCommand { readonly kind: 'command'; readonly schema_version: typeof SchemaUIEvent; readonly correlation_id: CorrelationId; readonly payload: import('./generated/uiEvent.gen').UIEvent }
export interface TranscriptLoadQueryPayload { readonly conversation_id: ConversationId | null }
export interface MessageSendCommand { readonly kind: 'command'; readonly schema_version: typeof Schema.MessageSend; readonly correlation_id: CorrelationId; readonly payload: SendCommandPayload }
export interface MessageCancelCommand { readonly kind: 'command'; readonly schema_version: typeof Schema.MessageCancel; readonly correlation_id: CorrelationId; readonly payload: CancelCommandPayload }
export interface ShellZoomCommand { readonly kind: 'command'; readonly schema_version: typeof Schema.ShellZoom; readonly correlation_id: CorrelationId; readonly payload: ShellZoomRequest }
export interface TranscriptLoadQuery { readonly kind: 'query'; readonly schema_version: typeof Schema.TranscriptLoad; readonly correlation_id: CorrelationId; readonly payload: TranscriptLoadQueryPayload }
export type OutboundEnvelope = MessageSendCommand | MessageCancelCommand | ShellZoomCommand | HostDiagnosticsQuery | UIEventCommand | TranscriptLoadQuery;
// --- Inbound (host -> page) payloads ---
export interface MessageAcceptedPayload {
  readonly accepted_agent_definition?: { readonly standing_agent_id: string; readonly revision: number; readonly soul_entry?: number; readonly role_entry?: number; readonly agent_instructions_entry?: number };
  readonly schema_version: typeof Schema.MessageAccepted; readonly operation_id: OperationId;
  readonly trace_id: TraceId; readonly causal: OpaqueCausal; readonly command_id: CommandId;
  readonly standing_agent_id: string; readonly conversation_id: ConversationId;
  readonly conversation_head_id: HeadId; readonly expected_conversation_generation: number;
  readonly message_id: string; readonly message_generation: number;
  readonly selected_binding: SelectedBinding; readonly state: 'accepted' | 'rejected' | 'held';
  readonly receipt_id: string | null; readonly hold: unknown | null; readonly error: TypedErrorWire | null;
  /** Optional canonical user input echoed by the host for pending-frame replay. */
  readonly input?: unknown;
  readonly delivery?: { readonly frame_id: string; readonly conversation_id: string; readonly conversation_sequence: number } | null;
}
type MessageStreamPayloadBase = {
  readonly schema_version: typeof Schema.MessageStream; readonly operation_id: OperationId;
  readonly trace_id: TraceId; readonly causal: StreamCausal; readonly stream_id: string;
  readonly sequence: number; readonly message_id: string;
  readonly provider_item_id: string | null; readonly terminal: boolean;
  readonly provider_phase?: 'commentary' | 'partial_answer' | 'final_answer' | null;
  readonly delivery?: { readonly frame_id: string; readonly conversation_id: string; readonly conversation_sequence: number } | null;
  readonly underlying_cause: UnderlyingCauseWire | null;
};
/** The stream event payload, narrowed so `delta`'s shape follows `event_type`
 * (this task's brief: "narrow MessageStreamPayload.delta ... to a
 * discriminated union by event_type"). */
export type MessageStreamPayload = MessageStreamPayloadBase & StreamDelta;
export interface MessageResultPayload {
  readonly schema_version: typeof Schema.MessageResult; readonly operation_id: OperationId;
  readonly trace_id: TraceId; readonly causal: OpaqueCausal; readonly standing_agent_id: string;
  readonly conversation_id: ConversationId; readonly message_id: string; readonly message_generation: number;
  readonly outcome: 'completed' | 'failed' | 'cancelled' | 'held' | 'interrupted'; readonly response: unknown | null;
  readonly partial_committed?: boolean;
  readonly conversation_head_id: HeadId; readonly conversation_generation: number;
  readonly actual_binding: ActualBinding | null; readonly stream_id: string | null;
  readonly last_sequence: number | null; readonly receipt_id: string; readonly error: TypedErrorWire | null;
  readonly delivery?: { readonly frame_id: string; readonly conversation_id: string; readonly conversation_sequence: number } | null;
}
export interface MessageErrorPayload {
  readonly schema_version: typeof Schema.MessageError; readonly operation_id: OperationId;
  readonly trace_id: TraceId; readonly message_id: string | null; readonly error: TypedErrorWire;
  readonly delivery?: { readonly frame_id: string; readonly conversation_id: string; readonly conversation_sequence: number } | null;
}
export interface HostReadyPayload {
  // string | number: the wire contract types config_revision "opaque string
  // or integer" and the wave-2 host posts the integer form (window.go
  // buildHostReady marshals uint64). Reconciled by the join; was `string`.
  readonly config_revision: string | number;
  readonly workspace_root: string;
  readonly workspace_source: string;
  readonly bindings: ReadonlyArray<HostBinding>;
  readonly registered_tools: ReadonlyArray<{ readonly name: string; readonly description: string }>;
  readonly standing: {
    readonly standing_agent_id: string; readonly conversation_id: ConversationId;
    readonly head_id: HeadId; readonly generation: number;
  };
  readonly endpoint?: SurfaceEndpoint;
  readonly standing_route?: StandingRoute;
  readonly attachment?: ConversationAttachment;
  readonly image_import_available?: boolean;
  /** Legacy singular status. `tool_faces` is the current complete snapshot. */
  readonly tool_face?: PalaceFaceState;
  readonly tool_faces?: readonly PalaceFaceState[];
  readonly global_work_counts?: { readonly running: number; readonly holds: number; readonly errors?: number; readonly unobserved: number; readonly as_of?: string; readonly scope?: string; readonly completeness?: string; readonly operations?: readonly import('./globalWorkRequests').ActiveConversationWork[] };
}
/** Value-only startup state emitted by the host independently of HostReady. */
export interface StartupStatusPayload {
  readonly startup_id: string;
  readonly config_revision: number;
  readonly command_id?: string;
  readonly phase: string;
  readonly stage?: string;
  readonly cause?: string;
  readonly message?: string;
  readonly attempt: number;
  readonly next_retry_at?: string;
}
export interface MessageAcceptedEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.MessageAccepted; readonly correlation_id: CorrelationId; readonly payload: MessageAcceptedPayload }
export interface MessageStreamEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.MessageStream; readonly correlation_id: CorrelationId; readonly payload: MessageStreamPayload }
export interface MessageResultEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.MessageResult; readonly correlation_id: CorrelationId; readonly payload: MessageResultPayload }
export interface MessageErrorEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.MessageError; readonly correlation_id: CorrelationId; readonly payload: MessageErrorPayload }
export interface HostReadyEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.HostReady; readonly correlation_id: CorrelationId; readonly payload: HostReadyPayload }
export interface StartupStatusEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.StartupStatus; readonly correlation_id: CorrelationId; readonly payload: StartupStatusPayload }
/** Page->host, posted by shell/useStageRect.ts on mount/resize/tab-change
 * (rAF-debounced). x/y/w/h are getBoundingClientRect() CSS px; dpr is
 * window.devicePixelRatio. Popup border boxes occlude only their own area. */
export interface StageOcclusion {
  readonly x: number; readonly y: number; readonly w: number; readonly h: number;
  readonly radius?: number;
}
export interface StageRectPayload {
  readonly panel: 'browser';
  readonly x: number; readonly y: number; readonly w: number; readonly h: number;
  readonly dpr: number; readonly visible: boolean;
  readonly occlusions?: readonly StageOcclusion[];
  /** Echo of a host observation, measured after its remeasure event. */
  readonly projection_epoch?: string;
  readonly projection_zoom?: number;
}
export interface BrowserStateEvent { readonly kind: 'event'; readonly schema_version: typeof Schema.BrowserState; readonly correlation_id: CorrelationId; readonly payload: BrowserStatePayload }
export interface HostDiagnosticsReplyEnvelope { readonly kind: 'reply'; readonly schema_version: typeof Schema.HostDiagnostics; readonly correlation_id: CorrelationId; readonly payload: HostDiagnosticsReply }
export interface TranscriptLoadReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.TranscriptLoad; readonly correlation_id: CorrelationId; readonly payload: TranscriptLoadReplyPayload }
export interface MessageCancelReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.MessageCancel; readonly correlation_id: CorrelationId; readonly payload: MessageCancelReplyPayload }
export interface ShellZoomReplyEnvelope { readonly kind: 'reply'; readonly schema_version: typeof Schema.ShellZoom; readonly correlation_id: CorrelationId; readonly payload: ShellZoomReply }
export interface BridgeErrorReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.BridgeError; readonly correlation_id: CorrelationId; readonly payload: BridgeErrorPayload }
export interface UsageSummaryReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.UsageSummary; readonly correlation_id: CorrelationId; readonly payload: UsageSummaryPayload }
export interface UsageHistoryReplyEnvelope { readonly kind: 'reply'; readonly schema_version: typeof Schema.UsageHistory; readonly correlation_id: CorrelationId; readonly payload: UsageHistoryPayload }
export interface BillingReportPageReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.BillingReport; readonly correlation_id: CorrelationId; readonly payload: BillingReportPage }
export interface ProviderTopologyReply { readonly kind: 'reply'; readonly schema_version: typeof PROVIDER_TOPOLOGY_SCHEMA; readonly correlation_id: CorrelationId; readonly payload: ProviderTopologyPayload }
export interface NativeCatalogReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.NativeCatalog; readonly correlation_id: CorrelationId; readonly payload: NativeCatalogOffer }
export interface NativeRefreshReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.NativeRefresh; readonly correlation_id: CorrelationId; readonly payload: NativeCatalogMutationReply }
export interface DAGSnapshotReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.DAGSnapshot; readonly correlation_id: CorrelationId; readonly payload: DAGSnapshot }
export interface DAGMutationReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.DAGMutation; readonly correlation_id: CorrelationId; readonly payload: DAGMutation }
export interface DAGLogExportReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.DAGLogExported; readonly correlation_id: CorrelationId; readonly payload: DAGLogExportReceipt }
export interface DAGHoldMutationReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.DAGHoldMutation; readonly correlation_id: CorrelationId; readonly payload: DAGHoldMutation }
export interface WorkerControlReply { readonly kind: 'reply'; readonly schema_version: typeof Schema.LiveControlQuery | typeof Schema.LiveControlCommand | typeof Schema.LiveControlRead | typeof Schema.LiveControlHistory; readonly correlation_id: CorrelationId; readonly payload: LiveControlReply }
export type InboundEnvelope =
  | MessageAcceptedEvent | MessageStreamEvent | MessageResultEvent | MessageErrorEvent | HostReadyEvent | StartupStatusEvent
  | HostDiagnosticsReplyEnvelope | TranscriptLoadReply | MessageCancelReply | ShellZoomReplyEnvelope | BridgeErrorReply | BrowserStateEvent | UsageSummaryReply | UsageHistoryReplyEnvelope | BillingReportPageReply | ProviderTopologyReply | NativeCatalogReply | NativeRefreshReply | DAGSnapshotReply | DAGMutationReply | DAGLogExportReply | DAGHoldMutationReply | WorkerControlReply;
// Checks the envelope shape and known schema; payload fields need their own validators.
export interface BridgeParseError {
  readonly ok: false;
  readonly reason: 'not-an-object' | 'invalid-kind' | 'missing-schema-version'
    | 'unknown-schema-version' | 'missing-correlation-id' | 'missing-payload';
  readonly received: unknown;
}
const INBOUND_SCHEMA_VALUES: ReadonlySet<string> = new Set([
  SchemaAskUserPending, SchemaAskUserAnswer, SchemaPermissionGrants, SchemaPermissionRevoke, PLAN.state, PLAN.decide,
  WEBMCP.state, WEBMCP.consentAnswer, WEBMCP.interactionAnswer, WEBMCP.grantForget,
  Schema.ReviewQuery,
  Schema.ReviewCommand,
  Schema.MessageAccepted, Schema.MessageStream, Schema.MessageResult, Schema.MessageError,
  Schema.HostReady, Schema.StartupStatus, Schema.HostDiagnostics, Schema.TranscriptLoad, Schema.ChildResultNavigation, Schema.ChildResultObservation, Schema.ChildResultCaptureRefusals, Schema.MessageCancel, Schema.BridgeError,
  Schema.BrowserState, Schema.BrowserControl, Schema.RecoveryInspect, Schema.RecoveryContinue,
  SchemaComputerUse,
  Schema.RecoveryPreview, Schema.RecoveryAdopt,
  Schema.RecoveryStop,
  Schema.JobsList, Schema.JobsStatus, Schema.JobsOutput, Schema.JobsCancel, Schema.JobsArchive, Schema.JobsUnarchive, Schema.JobsDelete, Schema.JobsArchived,
  Schema.UsageSummary,
  Schema.UsageHistory,
  Schema.BillingReport,
  PROVIDER_TOPOLOGY_SCHEMA,
  MODEL_READ, MODEL_REFRESH, ONBOARDING_API_KEY, ONBOARDING_LOCAL, ONBOARDING_WORKSPACE, CONVERSATION_WORKSPACE, CONVERSATION_SELECTION, AGENT_ROUTE, HEARTBEAT_CONTROL,
  Schema.ConfigRead, Schema.ConfigApply, Schema.ConfigFileStatus, Schema.RequestPolicySummary, Schema.TimePolicySummary, Schema.MoneyPolicySummary, Schema.PolicyParksRead, Schema.PolicyParkRule, Schema.RequestTargetsRead,
  SchemaMCPStatus, SchemaMCPControl, SchemaMCPCatalog,
  Schema.ConversationCatalog, Schema.ConversationNew, Schema.ConversationRename, Schema.AgentConversationNew, Schema.ConversationResume,
  Schema.ConversationPromote, Schema.ConversationDetach, Schema.ConversationDuplicate, Schema.ConversationTabPreference, Schema.GlobalWork, Schema.ConversationHydrate,
  Schema.ConversationModelChoice,
  Schema.ConversationFrames, Schema.ConversationAck,
  Schema.NativeCatalog, Schema.NativeRefresh,
  Schema.DAGSnapshot, Schema.DAGMutation, Schema.DAGLogExported, Schema.DAGHoldMutation,
  Schema.LiveControlQuery, Schema.LiveControlCommand, Schema.LiveControlRead, Schema.LiveControlHistory,
  SchemaOrphanInspect, SchemaOrphanRelease, Schema.OrphanReleased, SchemaNativeOrphanAbandon, Schema.NativeOrphanAbandoned,
  Schema.ImageImport,
  Schema.TeamsRead, Schema.TeamsSend, Schema.TeamsMarkRead, Schema.TeamsRecover,
  Schema.TeamsChannelsList, Schema.TeamsChannelsManage,
  Schema.AlertsRead, Schema.AlertsApply,
  Schema.CredentialDiscovery, Schema.SourceModels, Schema.NativeFilePick,
  Schema.CodexInstall, Schema.ClaudeCodeInstall, Schema.ClaudeCodeSignIn,
  Schema.PalaceDatabases, Schema.PalaceDatabaseCreate, Schema.PalaceRecent, Schema.PalaceSet,
  SchemaPalaceMemoryQuery, SchemaPalaceMemoryGet, SchemaPalaceMemoryMutate, Schema.PalaceGraphQuery, Schema.PalaceGraphMutate, SchemaPalaceSemanticEmbed, SchemaPalaceSemanticSearch, SchemaPalaceIndexStart, SchemaPalaceIndexStatus, SchemaPalaceIndexControl,
  Schema.PalaceRecallQuery,
  // Right-click menu clipboard requests and Browser-page outcomes arrive as host events.
  Schema.ClipboardRequest, Schema.ClipboardOutcome, Schema.ShellContextMenuCommand, Schema.ShellContextMenuNotice,
]);
function isRecord(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null; }
export function parseInbound(flat: unknown, expectedReplySchemas: readonly string[] = []): InboundEnvelope | BridgeParseError {
  if (!isRecord(flat)) return { ok: false, reason: 'not-an-object', received: flat };
  if (flat.kind !== 'event' && flat.kind !== 'reply') return { ok: false, reason: 'invalid-kind', received: flat.kind };
  if (typeof flat.schema_version !== 'string') return { ok: false, reason: 'missing-schema-version', received: flat.schema_version };
  // The pending request owns its reply schema; unsolicited events still need a known schema.
  if (!INBOUND_SCHEMA_VALUES.has(flat.schema_version)
    && !(flat.kind === 'reply' && expectedReplySchemas.includes(flat.schema_version)))
    return { ok: false, reason: 'unknown-schema-version', received: flat.schema_version };
  if (typeof flat.correlation_id !== 'string') return { ok: false, reason: 'missing-correlation-id', received: flat.correlation_id };
  if (!isRecord(flat.payload)) return { ok: false, reason: 'missing-payload', received: flat.payload };
  return flat as unknown as InboundEnvelope;
}
