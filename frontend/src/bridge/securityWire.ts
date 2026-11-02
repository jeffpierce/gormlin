// The operator's security position as the host sends and accepts it
// (internal/seam/security_config.go). Tools are allowed by default; a rule
// exists to deny, to ask, or to record an "always allow".
export const PERMISSION = {
  grants: 'gormlin.permission.grants.v1',
  revoke: 'gormlin.permission.revoke.v1',
} as const;

export type PermissionLevel = 'ask' | 'always_allow' | 'deny';
export type SandboxMode = 'os' | 'container';
export type EgressMode = 'default' | 'deny_private' | 'allowlist';
export const PERMISSION_LEVELS: readonly PermissionLevel[] = ['ask', 'always_allow', 'deny'];
export const EGRESS_MODES: readonly EgressMode[] = ['default', 'deny_private', 'allowlist'];

export interface PermissionRule { readonly subject: string; readonly agent: string; readonly scope: string; readonly level: PermissionLevel }
export interface AgentSandbox { readonly agent: string; readonly mode: SandboxMode; readonly image?: string }
export interface AgentEgress { readonly agent: string; readonly mode: EgressMode; readonly allow?: readonly string[] }
/** A stdio MCP server's own sandbox (internal/seam/mcp_client.go MCPSandbox); absent means os. */
export interface MCPSandbox { readonly mode: SandboxMode; readonly image?: string }
export interface SecurityConfig {
  readonly permissions: readonly PermissionRule[];
  readonly sandboxes: readonly AgentSandbox[];
  readonly egress: readonly AgentEgress[];
}
/** One in-memory "Allow for this conversation" grant; it ends when Gormlin stops. */
export interface PermissionGrant {
  readonly id: string; readonly conversation_id: string; readonly agent: string;
  readonly subject: string; readonly scope: string; readonly granted_at: string;
}
export interface PermissionGrantsClient {
  readonly permissionGrants: () => Promise<readonly PermissionGrant[]>;
  readonly revokePermissionGrant: (grantId: string) => Promise<readonly PermissionGrant[]>;
}

type Row = Record<string, unknown>;
const row = (value: unknown, label: string): Row => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Row;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const oneOf = <T extends string>(value: unknown, allowed: readonly T[], label: string): T => {
  if (typeof value !== 'string' || !(allowed as readonly string[]).includes(value)) throw new Error(`Malformed ${label}; expected ${allowed.join(', ')}.`);
  return value as T;
};
const list = (value: unknown, label: string): readonly unknown[] => {
  if (!Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value;
};

export function parseSecurity(value: unknown): SecurityConfig {
  const section = row(value === undefined ? { permissions: [], sandboxes: [], egress: [] } : value, 'config.security');
  return {
    permissions: list(section.permissions ?? [], 'config.security.permissions').map((item, i) => {
      const label = `config.security.permissions[${i}]`; const r = row(item, label);
      return { subject: text(r.subject, `${label}.subject`), agent: text(r.agent, `${label}.agent`), scope: text(r.scope, `${label}.scope`),
        level: oneOf(r.level, PERMISSION_LEVELS, `${label}.level`) };
    }),
    sandboxes: list(section.sandboxes ?? [], 'config.security.sandboxes').map((item, i) => {
      const label = `config.security.sandboxes[${i}]`; const r = row(item, label);
      return { agent: text(r.agent, `${label}.agent`), mode: oneOf(r.mode, ['os', 'container'] as const, `${label}.mode`),
        ...(r.image === undefined ? {} : { image: text(r.image, `${label}.image`) }) };
    }),
    egress: list(section.egress ?? [], 'config.security.egress').map((item, i) => {
      const label = `config.security.egress[${i}]`; const r = row(item, label);
      return { agent: text(r.agent, `${label}.agent`), mode: oneOf(r.mode, EGRESS_MODES, `${label}.mode`),
        ...(r.allow === undefined ? {} : { allow: list(r.allow, `${label}.allow`).map((host, h) => text(host, `${label}.allow[${h}]`)) }) };
    }),
  };
}

/** One stored decision for a web page's permission request (origin and permission name, "allow" or "block"). */
export interface PagePermissionRule { readonly origin: string; readonly permission: string; readonly decision: string }

export function parsePagePermissions(value: unknown): readonly PagePermissionRule[] {
  return list(value ?? [], 'config.page_permissions').map((item, i) => {
    const label = `config.page_permissions[${i}]`; const r = row(item, label);
    return { origin: text(r.origin, `${label}.origin`), permission: text(r.permission, `${label}.permission`), decision: text(r.decision, `${label}.decision`) };
  });
}

export function parseMCPSandbox(value: unknown, label: string): MCPSandbox | undefined {
  if (value === undefined || value === null) return undefined;
  const r = row(value, label);
  return { mode: oneOf(r.mode, ['os', 'container'] as const, `${label}.mode`), ...(r.image === undefined ? {} : { image: text(r.image, `${label}.image`) }) };
}

export function parseGrants(value: unknown): readonly PermissionGrant[] {
  const payload = row(value, 'permission grants');
  return list(payload.grants, 'permission grants').map((item, i) => {
    const label = `permission grants[${i}]`; const r = row(item, label);
    return { id: text(r.id, `${label}.id`), conversation_id: text(r.conversation_id, `${label}.conversation_id`), agent: text(r.agent, `${label}.agent`),
      subject: text(r.subject, `${label}.subject`), scope: text(r.scope, `${label}.scope`), granted_at: text(r.granted_at, `${label}.granted_at`) };
  });
}
