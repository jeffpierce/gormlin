import { SchemaNativeOrphanAbandon, SchemaOrphanInspect, SchemaOrphanRelease } from './generated/orphanRecovery.gen';
import type { OrphanInspectRequest, OrphanInspection, OrphanReleaseCommand, OrphanReleaseReply } from './generated/orphanRecovery.gen';
import type { ClientRequest } from './clientRequests';

export type { HostProcessState, OrphanInspection, OrphanReleaseReply } from './generated/orphanRecovery.gen';
/** The release actions the host qualifies; an inspection that names none means an ordinary release. */
export type OrphanReleaseAction = 'release_ordinary' | 'abandon_native';
/** The coordinates the owner check reads. */
export type OrphanDispatchCoordinate = OrphanInspectRequest;
export type OrphanReleaseInput = Pick<OrphanReleaseCommand, 'attachment_id' | 'attachment_revision' | 'conversation_id' | 'operation_id' | 'command_id'>;

export interface OrphanRecoveryClient {
  readonly orphanInspect: (payload: OrphanDispatchCoordinate) => Promise<OrphanInspection>;
  readonly orphanRelease: (payload: OrphanReleaseInput) => Promise<OrphanReleaseReply>;
  readonly orphanAbandonNative: (payload: OrphanReleaseInput) => Promise<OrphanReleaseReply>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here. The host
// keeps a native abandonment's retained context; the page gets the receipt.
export function orphanRecoveryRequests(request: ClientRequest): OrphanRecoveryClient {
  const coordinate = (c: OrphanDispatchCoordinate): OrphanDispatchCoordinate => ({
    attachment_id: c.attachment_id, attachment_revision: c.attachment_revision, conversation_id: c.conversation_id,
    operation_id: c.operation_id, expected_head_id: c.expected_head_id, expected_generation: c.expected_generation,
  });
  const release = async (schema: string, command: OrphanReleaseInput): Promise<OrphanReleaseReply> => {
    const { attachment_id, attachment_revision, conversation_id, operation_id, command_id } = command;
    return (await request('command', schema, { attachment_id, attachment_revision, conversation_id, operation_id, command_id }, [schema], 30_000)) as OrphanReleaseReply;
  };
  return {
    async orphanInspect(c) { return (await request('query', SchemaOrphanInspect, { ...coordinate(c) }, [SchemaOrphanInspect], 30_000)) as OrphanInspection; },
    orphanRelease: (command) => release(SchemaOrphanRelease, command),
    orphanAbandonNative: (command) => release(SchemaNativeOrphanAbandon, command),
  };
}
