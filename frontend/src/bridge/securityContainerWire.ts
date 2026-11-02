import type { AgentEgress, AgentSandbox } from './securityWire';

export const CONTAINER_RUNTIME = {
  read: 'gormlin.sandbox.container_runtime.v1',
  refresh: 'gormlin.sandbox.container_runtime_refresh.v1',
} as const;

/** The detected container runtime (internal/sandbox/container/detect.go). `cause` is set when none is available. */
export interface ContainerRuntimeState {
  readonly runtime: string; readonly path: string; readonly version: string; readonly available: boolean; readonly cause: string;
}
export interface ContainerRuntimeClient {
  readonly containerRuntime: () => Promise<ContainerRuntimeState>;
  readonly refreshContainerRuntime: () => Promise<ContainerRuntimeState>;
}

type Row = Record<string, unknown>;
const field = (r: Row, key: string): string => {
  const value = r[key];
  if (typeof value !== 'string') throw new Error(`Malformed container runtime.${key}.`);
  return value;
};

export function parseContainerRuntime(value: unknown): ContainerRuntimeState {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed container runtime.');
  const r = value as Row;
  if (typeof r.available !== 'boolean') throw new Error('Malformed container runtime.available.');
  return { runtime: field(r, 'runtime'), path: field(r, 'path'), version: field(r, 'version'), available: r.available, cause: field(r, 'cause') };
}

/** The refusal a container launch makes for an egress mode it cannot enforce; Admin shows it on the agent's row. */
export function containerEgressConflict(sandbox: AgentSandbox | undefined, egress: AgentEgress | undefined): string | null {
  if (sandbox?.mode !== 'container' || egress === undefined || egress.mode === 'default') return null;
  return `a container cannot enforce ${egress.mode}`;
}
