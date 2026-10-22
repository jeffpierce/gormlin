import type { ModelRouteBinding } from './providerModelsWire';
import type { ConversationModelChoice } from './conversationModelChoiceRequests';

export interface ConversationCoordinate {
  readonly conversation_id: string;
  readonly standing_agent_id: string;
  readonly head_id: string;
  readonly generation: number;
}

export interface StandingRoute {
  readonly standing_route_id: string;
  readonly route_key: string;
  readonly route_revision: number;
  readonly target: ConversationCoordinate;
}

export interface SurfaceEndpoint {
  readonly endpoint_id: string;
  readonly endpoint_generation: number;
  readonly principal_id: string;
  readonly host_id: string;
}

export interface ConversationAttachment {
  readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly endpoint_id: string;
  readonly endpoint_generation: number;
  readonly conversation_id: string;
  readonly acknowledged_sequence: number;
  readonly closed: boolean;
}

export interface ConversationCatalogEntry extends ConversationCoordinate {
  readonly title: string;
  readonly metadata_revision: number;
  readonly root_conversation_id: string;
  readonly parent_conversation_id: string | null;
  readonly branch_head_id: string | null;
  readonly created_at: string;
  readonly is_current_main: boolean;
  readonly is_current_agent_main: boolean;
  readonly spawned_child: boolean;
}

export interface ConversationCatalogReply {
  readonly catalog_revision: number;
  readonly standing_route: StandingRoute;
  readonly conversations: readonly ConversationCatalogEntry[];
  readonly next_cursor: string | null;
}

export interface ConversationMutationReply {
  readonly command_id: string;
  readonly operation_id: string;
  readonly trace_id: string;
  readonly receipt_id: string;
  readonly action: string;
  readonly catalog_revision: number;
  readonly standing_route: StandingRoute;
  readonly conversation: ConversationCoordinate;
  readonly attachment: ConversationAttachment | null;
  readonly pinned?: boolean;
  readonly muted?: boolean;
  readonly presentation_revision?: number;
  readonly presentation_updates?: readonly ConversationPresentationUpdate[];
}

export interface ConversationPresentationUpdate {
  readonly conversation_id: string;
  readonly pinned: boolean;
  readonly muted: boolean;
  readonly presentation_revision: number;
}

export interface ConversationScope extends ConversationCoordinate {
  readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly endpoint_id?: string;
  readonly endpoint_generation?: number;
}

export interface ConversationFrame {
  readonly frame_id: string;
  readonly conversation_id: string;
  readonly conversation_sequence: number;
  readonly operation_id: string;
  readonly schema_version: string;
  readonly payload: unknown;
  readonly created_at: string;
  readonly delivery?: { readonly frame_id: string; readonly conversation_id: string; readonly conversation_sequence: number } | null;
}

export interface ConversationHydrationReply {
  readonly last_accepted_binding?: { readonly binding: ModelRouteBinding; readonly conversation_sequence: number } | null;
  readonly model_choice?: ConversationModelChoice | null;
  readonly attachment: ConversationAttachment;
  readonly transcript: { readonly conversation_id: string; readonly standing_agent_id: string; readonly head_id: string; readonly generation: number; readonly messages: readonly unknown[] };
  readonly snapshot_sequence: number;
  readonly pending_frames: readonly ConversationFrame[];
  readonly legacy_transcript_coverage: boolean;
  readonly dispatches?: readonly { readonly operation_id: string; readonly command_id: string; readonly state: string; readonly active: boolean; readonly accepted_at: string; readonly effect_started_at: string | null; readonly owning_endpoint_id: string; readonly owning_endpoint_generation: number; readonly same_endpoint: boolean; readonly expected_head_id: string; readonly expected_generation: number }[];
}

export interface ConversationFramePage {
  readonly attachment: ConversationAttachment;
  readonly frames: readonly ConversationFrame[];
  /** Last durable sequence scanned. The server returns every public frame in
   * (after_sequence, through_sequence], while filtering private journal rows. */
  readonly through_sequence: number;
  readonly has_more: boolean;
}
export interface ConversationAckReply {
  readonly acknowledged_sequence: number;
}

export interface ConversationCatalogRequest { readonly limit?: number; readonly cursor?: string; readonly expected_catalog_revision?: number }
export interface NewConversationRequest { readonly command_id?: string; readonly standing_route_id: string; readonly title?: string }
export interface RenameConversationRequest { readonly command_id?: string; readonly conversation_id: string; readonly expected_metadata_revision: number; readonly title: string }
export interface ResumeConversationRequest { readonly command_id?: string; readonly conversation_id: string }
export interface PromoteConversationRequest { readonly command_id?: string; readonly standing_route_id: string; readonly expected_route_revision: number; readonly conversation_id: string; readonly expected_head_id: string; readonly expected_conversation_generation: number }
export interface DetachConversationRequest { readonly command_id?: string; readonly attachment_id: string; readonly expected_attachment_revision: number }
export interface DuplicateConversationRequest { readonly command_id?: string; readonly attachment_id: string; readonly expected_attachment_revision: number; readonly conversation_id: string; readonly expected_head_id: string; readonly expected_conversation_generation: number; readonly title?: string }
export interface ConversationTabPreferenceRequest { readonly command_id?: string; readonly attachment_id: string; readonly expected_attachment_revision: number; readonly conversation_id: string; readonly expected_presentation_revision?: number; readonly pinned?: boolean; readonly muted?: boolean }
export interface ConversationHydrateRequest { readonly attachment_id: string; readonly attachment_revision: number; readonly conversation_id: string }
export interface ConversationFramesRequest { readonly attachment_id: string; readonly attachment_revision: number; readonly conversation_id: string; readonly after_sequence: number; readonly limit?: number }
export interface ConversationAckRequest { readonly attachment_id: string; readonly attachment_revision: number; readonly conversation_id: string; readonly through_sequence: number }

export interface NewAgentConversationRequest { readonly command_id?: string; readonly standing_agent_id: string; readonly title?: string }
