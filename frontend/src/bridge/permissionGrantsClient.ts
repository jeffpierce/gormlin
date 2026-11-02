import { SchemaPermissionGrants, SchemaPermissionRevoke } from './generated/permissionGrants.gen';
import type { PermissionGrant, PermissionGrantsReply } from './generated/permissionGrants.gen';
import type { ClientRequest } from './clientRequests';

export interface PermissionGrantsClient {
  readonly permissionGrants: () => Promise<readonly PermissionGrant[]>;
  readonly revokePermissionGrant: (grantId: string) => Promise<readonly PermissionGrant[]>;
}

export function permissionGrantsRequests(request: ClientRequest): PermissionGrantsClient {
  return {
    permissionGrants: async () => ((await request('query', SchemaPermissionGrants, {}, [SchemaPermissionGrants], 15_000)) as PermissionGrantsReply).grants,
    revokePermissionGrant: async (grantId) => ((await request('command', SchemaPermissionRevoke, { grant_id: grantId }, [SchemaPermissionRevoke], 15_000)) as PermissionGrantsReply).grants,
  };
}
