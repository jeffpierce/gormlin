<<<<<<< HEAD:.fucked/x1-route/nativeCatalogWire.ts
import type { ConversationCoordinate, ConversationMutationReply } from './conversationWire';
import type { RouteModelChoice } from './routeModelChoiceClient';
=======
import type { ConversationCoordinate } from './generated/conversation.gen';
import type { ConversationMutationReply } from './conversationClient';
import type { RouteModelChoice } from './routeModelChoiceWire';
>>>>>>> x4-stream:frontend/src/bridge/nativeCatalogWire.ts
import type { NativeHomeAffinity } from './nativeHomeWire';
export type { NativeHomeAffinity } from './nativeHomeWire';

export type NativeExecutionMode = 'ordinary' | 'native_agent';

export interface NativeCatalogBinding {
  readonly model_binding_id: string;
  readonly account_id: string;
  readonly route_instance_id: string;
  readonly route_type_id: string;
  readonly route_generation: number;
  readonly vendor_model_id: string;
  readonly execution_mode: NativeExecutionMode;
}

export interface ToolCatalogFingerprint {
  readonly digest: string;
  readonly count: number;
}

/** Matches seam.RouteModelCoordinate; unavailable inventory has Go's zero time. */
export interface NativeCatalogRouteModel extends RouteModelChoice {
  readonly observation_at: string;
  readonly observation_provenance?: '' | 'retained' | 'unavailable';
}

export interface NativeCatalogSnapshot {
  readonly config_revision: number;
  readonly binding: NativeCatalogBinding;
  readonly route_model?: NativeCatalogRouteModel;
  readonly native_home: NativeHomeAffinity;
  readonly tools: ToolCatalogFingerprint;
}

export interface NativeCatalogQuery {
  readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly conversation_id: string;
  readonly expected_head_id: string;
  readonly expected_generation: number;
  readonly model_binding_id: string;
  readonly route_model?: RouteModelChoice;
}

export type NativeCatalogAction = 'prepare' | 'cancel';

export interface NativeCatalogCommand extends NativeCatalogQuery {
  readonly command_id: string;
  readonly action: NativeCatalogAction;
  readonly expected_fingerprint?: string;
  readonly refresh_command_id?: string;
}

export interface NativeCatalogRefreshRef {
  readonly command_id: string;
  readonly receipt_id: string;
  readonly source_receipt_id: string;
  readonly source_session_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly snapshot: NativeCatalogSnapshot | null;
}

export type NativeCatalogRefreshStatus = 'pending' | 'consumed' | 'superseded' | 'cancelled';

export interface NativeCatalogRefreshState extends NativeCatalogRefreshRef {
  readonly state: NativeCatalogRefreshStatus;
  readonly operation_id?: string;
}

export interface NativeCatalogOffer {
  readonly conversation: ConversationCoordinate;
  readonly available: boolean;
  readonly pending_stale: boolean;
  readonly reason: string;
  readonly fingerprint?: string;
  readonly snapshot: NativeCatalogSnapshot | null;
  readonly source_receipt_id?: string;
  readonly source_session_id?: string;
  readonly refresh?: NativeCatalogRefreshState;
  readonly provider_effect: boolean;
}

export interface NativeCatalogMutationReply extends Omit<ConversationMutationReply, 'native_refresh'> {
  readonly native_refresh?: NativeCatalogRefreshState;
}
