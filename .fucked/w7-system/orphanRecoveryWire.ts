export type OwnerState = 'alive' | 'dead' | 'unavailable' | 'failed' | 'unsupported' | 'interrupted' | string;
export type OrphanReleaseAction = 'release_ordinary' | 'abandon_native';

export interface OrphanAttachmentCoordinate {
  readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly conversation_id: string;
}

export interface OrphanDispatchCoordinate extends OrphanAttachmentCoordinate {
  readonly operation_id: string;
  readonly expected_head_id: string;
  readonly expected_generation: number;
}

export interface OrphanInspection {
  readonly observation_id: string;
  readonly operation_id: string;
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly owner: { readonly state: OwnerState; readonly reason: string; readonly observed_at: string };
  /** Host-qualified action. Missing is the legacy ordinary-release shape. */
  readonly release_action?: OrphanReleaseAction;
  readonly release_allowed: boolean;
  readonly remote_outcome: string;
  readonly message: string;
}

export interface OrphanReleaseReply {
  readonly command_id: string;
  readonly receipt_id: string;
  readonly action_operation_id: string;
  readonly operation_id: string;
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly outcome: string;
  readonly remote_outcome: string;
  readonly created_at: string;
  readonly message: string;
}

export interface NativeOrphanReleaseReply extends OrphanReleaseReply {
  /** Native context is retained for the continuation worker. The page does
   * not select an account, home, credential, or replacement route from it. */
  readonly context: unknown;
}

export interface OrphanRecoveryClient {
  readonly orphanInspect: (payload: OrphanDispatchCoordinate) => Promise<OrphanInspection>;
  readonly orphanRelease: (payload: OrphanDispatchCoordinate & { readonly command_id?: string; readonly observation_id: string; readonly acknowledge_uncertainty: boolean }) => Promise<OrphanReleaseReply>;
  readonly orphanAbandonNative: (payload: OrphanDispatchCoordinate & { readonly command_id: string; readonly observation_id: string; readonly acknowledge_uncertainty: boolean }) => Promise<NativeOrphanReleaseReply>;
}
