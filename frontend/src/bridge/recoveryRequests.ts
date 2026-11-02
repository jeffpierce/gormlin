import {
  SchemaRecoveryAdopt, SchemaRecoveryContinue, SchemaRecoveryInspect, SchemaRecoveryPreview, SchemaRecoveryStop,
} from './generated/recovery.gen';
import type {
  RecoveryAdoptPayload, RecoveryAdoptReply, RecoveryContinuePayload, RecoveryContinueReply, RecoveryInspectPayload,
  RecoveryInspectReply, RecoveryPreviewPayload, RecoveryPreviewReply, RecoveryStopPayload, RecoveryStopReply,
} from '../recovery/recoveryTypes';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here. The host
// validates every recovery request against the exact conversation head and attempt.
export function recoveryRequests(request: Request, adopted?: (reply: RecoveryAdoptReply) => void) {
  return {
    async recoveryStop(payload: RecoveryStopPayload): Promise<RecoveryStopReply> {
      return (await request('command', SchemaRecoveryStop, { ...payload }, [SchemaRecoveryStop], 60_000)) as RecoveryStopReply;
    },
    async recoveryPreview(payload: RecoveryPreviewPayload): Promise<RecoveryPreviewReply> {
      return (await request('query', SchemaRecoveryPreview, { ...payload }, [SchemaRecoveryPreview], 45_000)) as RecoveryPreviewReply;
    },
    async recoveryAdopt(payload: RecoveryAdoptPayload): Promise<RecoveryAdoptReply> {
      const reply = (await request('command', SchemaRecoveryAdopt, { ...payload }, [SchemaRecoveryAdopt], 45_000)) as RecoveryAdoptReply;
      if (reply.outcome === 'adopted_completed') adopted?.(reply);
      return reply;
    },
    async recoveryInspect(payload: RecoveryInspectPayload): Promise<RecoveryInspectReply> {
      return (await request('query', SchemaRecoveryInspect, { ...payload }, [SchemaRecoveryInspect], 30_000)) as RecoveryInspectReply;
    },
    async recoveryContinue(payload: RecoveryContinuePayload): Promise<RecoveryContinueReply> {
      return (await request('command', SchemaRecoveryContinue, { ...payload }, [SchemaRecoveryContinue], 30_000)) as RecoveryContinueReply;
    },
  };
}
