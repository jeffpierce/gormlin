import type {
  RecoveryAdoptRequest, RecoveryContinueRequest, RecoveryInspectRequest, RecoveryStopRequest,
} from '../bridge/generated/recovery.gen';

export {
  SchemaRecoveryAdopt as RECOVERY_ADOPT, SchemaRecoveryContinue as RECOVERY_CONTINUE, SchemaRecoveryInspect as RECOVERY_INSPECT,
  SchemaRecoveryPreview as RECOVERY_PREVIEW, SchemaRecoveryStop as RECOVERY_STOP,
} from '../bridge/generated/recovery.gen';
export type {
  RecoveryAction, RecoveryAdoptReply, RecoveryAttemptView, RecoveryContinueReply, RecoveryInspectReply, RecoveryPreviewReply, RecoveryStopReply,
} from '../bridge/generated/recovery.gen';

export type RecoveryInspectPayload = RecoveryInspectRequest;
export type RecoveryContinuePayload = RecoveryContinueRequest;
/** A preview names the exact attempt. */
export type RecoveryPreviewPayload = RecoveryInspectRequest & { readonly attempt_operation_id: string };
export type RecoveryAdoptPayload = RecoveryAdoptRequest;
export type RecoveryStopPayload = RecoveryStopRequest;
