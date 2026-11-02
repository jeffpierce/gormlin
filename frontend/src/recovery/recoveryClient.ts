import type { HostClient } from '../bridge/client';
import {
  RECOVERY_CONTINUE,
  RECOVERY_INSPECT,
  RECOVERY_ADOPT,
  RECOVERY_PREVIEW,
  RECOVERY_STOP,
  type RecoveryAdoptPayload,
  type RecoveryAdoptReply,
  type RecoveryContinuePayload,
  type RecoveryContinueReply,
  type RecoveryInspectPayload,
  type RecoveryInspectReply,
  type RecoveryPreviewPayload,
  type RecoveryPreviewReply,
  type RecoveryStopPayload,
  type RecoveryStopReply,
} from './recoveryTypes';

/**
 * The shared HostClient owns correlation, timeout, and host-state handling.
 * This leaf only maps the required recovery methods to UI names.
 */
export interface RecoveryClient {
  readonly inspect: (payload: RecoveryInspectPayload) => Promise<RecoveryInspectReply>;
  readonly continueSaved: (payload: RecoveryContinuePayload) => Promise<RecoveryContinueReply>;
  readonly preview: (payload: RecoveryPreviewPayload) => Promise<RecoveryPreviewReply>;
  readonly adopt: (payload: RecoveryAdoptPayload) => Promise<RecoveryAdoptReply>;
  readonly stop: (payload: RecoveryStopPayload) => Promise<RecoveryStopReply>;
}

export function createRecoveryClient(client: HostClient): RecoveryClient {
  return {
    inspect: (payload) => client.recoveryInspect(payload),
    continueSaved: (payload) => client.recoveryContinue(payload),
    preview: (payload) => client.recoveryPreview(payload),
    adopt: (payload) => client.recoveryAdopt(payload),
    stop: (payload) => client.recoveryStop(payload),
  };
}

export { RECOVERY_ADOPT, RECOVERY_CONTINUE, RECOVERY_INSPECT, RECOVERY_PREVIEW, RECOVERY_STOP };
