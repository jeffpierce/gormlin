import { PERMISSION, parseGrants, type PermissionGrantsClient } from './securityWire';
import type { ClientRequest } from './clientRequests';

export function permissionGrantsRequests(request: ClientRequest): PermissionGrantsClient {
  return {
    permissionGrants: () => request('query', PERMISSION.grants, {}, [PERMISSION.grants], 15_000).then(parseGrants),
    revokePermissionGrant: (grantId: string) => request('command', PERMISSION.revoke, { grant_id: grantId }, [PERMISSION.revoke], 15_000).then(parseGrants),
  };
}
