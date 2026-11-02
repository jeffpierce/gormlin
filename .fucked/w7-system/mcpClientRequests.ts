import { Schema } from './schemaNames';
import type { MCPClientRequests, MCPCatalogPage, MCPCatalogRequest, MCPControlRequest, MCPServerState, MCPStatusReply } from './mcpClientWire';
import type { ClientRequest } from './clientRequests';

type Row = Record<string, unknown>;
const object = (value: unknown, label: string): Row => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Row;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new Error(`Malformed ${label}.`);
  return value;
};
const bool = (value: unknown, label: string): boolean => {
  if (typeof value !== 'boolean') throw new Error(`Malformed ${label}.`);
  return value;
};
const serverState = (value: unknown, label = 'MCP server state'): MCPServerState => {
  const row = object(value, label);
  return { name: text(row.name, `${label}.name`), transport: text(row.transport, `${label}.transport`),
    saved_enabled: bool(row.saved_enabled, `${label}.saved_enabled`), runtime_enabled: bool(row.runtime_enabled, `${label}.runtime_enabled`),
    state: text(row.state, `${label}.state`), generation: integer(row.generation, `${label}.generation`),
    config_revision: integer(row.config_revision, `${label}.config_revision`), catalog_count: integer(row.catalog_count, `${label}.catalog_count`),
    catalog_stale: bool(row.catalog_stale, `${label}.catalog_stale`), observed_at: text(row.observed_at, `${label}.observed_at`),
    ...(row.cause === undefined ? {} : { cause: text(row.cause, `${label}.cause`) }),
    ...(row.resolved_command === undefined ? {} : { resolved_command: text(row.resolved_command, `${label}.resolved_command`) }),
    ...(row.process_id === undefined ? {} : { process_id: integer(row.process_id, `${label}.process_id`) }),
    ...(row.protocol_version === undefined ? {} : { protocol_version: text(row.protocol_version, `${label}.protocol_version`) }) };
};
const statusReply = (value: unknown): MCPStatusReply => {
  const row = object(value, 'MCP status');
  if (!Array.isArray(row.servers)) throw new Error('Malformed MCP status servers.');
  return { observed_at: text(row.observed_at, 'MCP status observed_at'), servers: row.servers.map((item, index) => serverState(item, `MCP status servers[${index}]`)) };
};
const catalogPage = (value: unknown): MCPCatalogPage => {
  const row = object(value, 'MCP catalog page');
  if (!Array.isArray(row.tools)) throw new Error('Malformed MCP catalog tools.');
  const next = row.next_offset === null ? null : integer(row.next_offset, 'MCP catalog next_offset');
  return { server: text(row.server, 'MCP catalog server'), tool_count: integer(row.tool_count, 'MCP catalog tool_count'),
    offset: integer(row.offset, 'MCP catalog offset'), returned_count: integer(row.returned_count, 'MCP catalog returned_count'),
    catalog_bytes: integer(row.catalog_bytes, 'MCP catalog catalog_bytes'), omitted_count: integer(row.omitted_count, 'MCP catalog omitted_count'),
    next_offset: next, truncated: bool(row.truncated, 'MCP catalog truncated'),
    tools: row.tools.map((item, index) => object(item, `MCP catalog tools[${index}]`)) };
};

export function mcpClientRequests(request: ClientRequest): MCPClientRequests {
  return {
    async mcpStatus() { return statusReply(await request('query', Schema.MCPStatus, {}, [Schema.MCPStatus], 60_000)); },
    async mcpControl(payload: MCPControlRequest) {
      if (!payload.server_name || !['enable', 'disable', 'reconnect'].includes(payload.action)) throw new Error('Invalid MCP server control request.');
      const reply = serverState(await request('command', Schema.MCPControl, payload as unknown as Row, [Schema.MCPControl], 60_000));
      if (reply.name !== payload.server_name) throw new Error('MCP control reply names a different server.');
      return reply;
    },
    async mcpCatalog(payload: MCPCatalogRequest) {
      if (!payload.server || !Number.isSafeInteger(payload.offset) || payload.offset < 0) throw new Error('Invalid MCP catalog request.');
      const reply = catalogPage(await request('query', Schema.MCPCatalog, payload as unknown as Row, [Schema.MCPCatalog], 60_000));
      if (reply.server !== payload.server || reply.offset !== payload.offset) throw new Error('MCP catalog reply does not match the requested server and offset.');
      return reply;
    },
  };
}
