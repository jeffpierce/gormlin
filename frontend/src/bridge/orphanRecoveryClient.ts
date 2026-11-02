import { SchemaNativeOrphanAbandon, SchemaOrphanInspect, SchemaOrphanRelease } from './generated/orphanRecovery.gen';
import type { OrphanInspectRequest, OrphanInspection, OrphanReleaseCommand, OrphanReleaseReply } from './generated/orphanRecovery.gen';
import type { ClientRequest } from './clientRequests';

export type { HostProcessState, OrphanInspection, OrphanReleaseReply } from './generated/orphanRecovery.gen';
/** The release actions the host qualifies; an inspection that names none means an ordinary release. */
export type OrphanReleaseAction = 'release_ordinary' | 'abandon_native';
/** The exact dispatch an owner check or release names (the generated inspect request). */
export type OrphanDispatchCoordinate = OrphanInspectRequest;
export type OrphanReleaseInput = OrphanDispatchCoordinate & Pick<OrphanReleaseCommand, 'observation_id' | 'acknowledge_uncertainty'>;

export interface OrphanRecoveryClient {
  readonly orphanInspect: (payload: OrphanDispatchCoordinate) => Promise<OrphanInspection>;
  readonly orphanRelease: (payload: OrphanReleaseInput & { readonly command_id?: string }) => Promise<OrphanReleaseReply>;
  readonly orphanAbandonNative: (payload: OrphanReleaseInput & { readonly command_id: string }) => Promise<OrphanReleaseReply>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here. The host
// keeps a native abandonment's retained context; the page gets the receipt.
export function orphanRecoveryRequests(request: ClientRequest): OrphanRecoveryClient {
  const coordinate = (c: OrphanDispatchCoordinate): OrphanDispatchCoordinate => ({
    attachment_id: c.attachment_id, attachment_revision: c.attachment_revision, conversation_id: c.conversation_id,
    operation_id: c.operation_id, expected_head_id: c.expected_head_id, expected_generation: c.expected_generation,
  });
  const release = async (schema: string, command: OrphanReleaseInput & { readonly command_id: string }): Promise<OrphanReleaseReply> => {
    if (command.acknowledge_uncertainty !== true) throw new Error('Release requires explicit acknowledgement of remote uncertainty.');
    const body: OrphanReleaseCommand = { ...coordinate(command), command_id: command.command_id, observation_id: command.observation_id, acknowledge_uncertainty: command.acknowledge_uncertainty };
    return (await request('command', schema, { ...body }, [schema], 30_000)) as OrphanReleaseReply;
  };
  return {
    async orphanInspect(c) { return (await request('query', SchemaOrphanInspect, { ...coordinate(c) }, [SchemaOrphanInspect], 30_000)) as OrphanInspection; },
    orphanRelease: (command) => release(SchemaOrphanRelease, { ...command, command_id: command.command_id ?? crypto.randomUUID() }),
    orphanAbandonNative(command) {
      if (command.command_id === '') return Promise.reject(new Error('Native abandonment requires a command ID.'));
      return release(SchemaNativeOrphanAbandon, command);
    },
  };
}
