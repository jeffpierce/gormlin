import { SchemaContainerRuntime, SchemaContainerRuntimeRefresh, SchemaPermissionGrants, SchemaPermissionRevoke } from './generated/security.gen';
import type { AgentEgress, AgentSandbox, ContainerRuntimeState, EgressMode, PermissionGrant, PermissionGrantsReply, PermissionLevel, SecurityConfig } from './generated/security.gen';
import type { ClientRequest } from './clientRequests';

export type { AgentEgress, AgentSandbox, ContainerRuntimeState, EgressMode, MCPSandbox, PagePermissionRule, PermissionGrant, PermissionLevel, PermissionRule, SandboxMode, SecurityConfig } from './generated/security.gen';

// The levels an operator may choose in Admin. "allow_conversation" is an Ask
// card's grant: it lives in memory and never appears in a stored rule.
export const PERMISSION_LEVELS: readonly PermissionLevel[] = ['ask', 'always_allow', 'deny'];
export const EGRESS_MODES: readonly EgressMode[] = ['default', 'deny_private', 'allowlist'];

/** The config reply omits empty security lists; Admin edits them as arrays. */
export type SecurityPosition = Required<SecurityConfig>;
export function securityPosition(section: SecurityConfig | undefined): SecurityPosition {
  return { permissions: section?.permissions ?? [], sandboxes: section?.sandboxes ?? [], egress: section?.egress ?? [] };
}

export interface SecurityClient {
  readonly permissionGrants: () => Promise<readonly PermissionGrant[]>;
  readonly revokePermissionGrant: (grantId: string) => Promise<readonly PermissionGrant[]>;
  readonly containerRuntime: () => Promise<ContainerRuntimeState>;
  readonly refreshContainerRuntime: () => Promise<ContainerRuntimeState>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function securityRequests(request: ClientRequest): SecurityClient {
  const grants = async (kind: 'query' | 'command', schema: string, payload: Record<string, unknown>) =>
    ((await request(kind, schema, payload, [schema], 15_000)) as PermissionGrantsReply).grants;
  return {
    permissionGrants: () => grants('query', SchemaPermissionGrants, {}),
    revokePermissionGrant: (grantId) => grants('command', SchemaPermissionRevoke, { grant_id: grantId }),
    containerRuntime: async () => (await request('query', SchemaContainerRuntime, {}, [SchemaContainerRuntime], 15_000)) as ContainerRuntimeState,
    // Detection shells out to the runtime CLI; the host bounds each probe at 30s.
    refreshContainerRuntime: async () => (await request('command', SchemaContainerRuntimeRefresh, {}, [SchemaContainerRuntimeRefresh], 45_000)) as ContainerRuntimeState,
  };
}

/** The refusal exec and background jobs make for an egress mode neither a container nor the OS sandbox can enforce; Admin shows it on the agent's row. */
export function containerEgressConflict(sandbox: AgentSandbox | undefined, egress: AgentEgress | undefined): string | null {
  if (egress === undefined || egress.mode === 'default') return null;
  return sandbox?.mode === 'container' ? `a container cannot enforce ${egress.mode}` : `the OS sandbox cannot enforce ${egress.mode}; the agent's commands and jobs are refused`;
}
