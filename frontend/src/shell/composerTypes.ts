import type { HostReady } from '../bridge/client';
import type { ImageImportAttachment, ImageImportState } from '../bridge/generated/imageImport.gen';

/** The host-owned binding coordinates exposed by host.ready. */
export type ComposerBinding = HostReady['bindings'][number];

export type ComposerOperationState =
  | 'requested'
  | 'pending'
  | 'cancelling'
  | 'completed'
  | 'cancelled'
  | 'failed'
  | 'held'
  | 'interrupted';

/** A send's UI state. operationId is null until the host accepts the request. */
export interface ComposerOperation {
  readonly requestId: string;
  readonly operationId: string | null;
  readonly label: string;
  readonly state: ComposerOperationState;
}

export interface ImageChooserCapture {
  readonly controllerId: string; readonly page_token: string; readonly conversation_id: string;
  readonly standing_agent_id: string; readonly head_id: string; readonly generation: number;
  readonly surface_target_id: string; readonly surface_generation: number;
  readonly attachment_id: string; readonly attachment_revision: number; readonly draft_id: string;
}

export interface ComposerImage {
  readonly id: string; readonly file: File; readonly filename: string; readonly size: number;
  /** Whether file contains the original bytes or merely stands in for a host-owned object. */
  readonly fileSource: 'local' | 'host-placeholder';
  readonly mediaType: string; readonly capture: ImageChooserCapture; readonly requestId: string;
  readonly uploadId?: string; readonly offset: number; readonly state: ImageImportState;
  readonly canonical?: ImageImportAttachment; readonly width?: number; readonly height?: number;
  readonly errorCode?: string; readonly error?: string;
}
