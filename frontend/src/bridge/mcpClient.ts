import { SchemaMCPCatalog, SchemaMCPControl, SchemaMCPStatus } from './generated/mcpClient.gen';
import type { MCPCatalogPage, MCPCatalogRequest, MCPControlRequest, MCPServerState, MCPStatusReply } from './generated/mcpClient.gen';
import type { ClientRequest } from './clientRequests';

export type { MCPCatalogRequest, MCPControlRequest, MCPServerState, MCPStatusReply } from './generated/mcpClient.gen';

/** One tool descriptor as the external server sent it: untrusted, so each is narrowed to an object here and every field is checked where it is shown. */
export type MCPCatalogTool = Readonly<Record<string, unknown>>;
export type MCPCatalogView = Omit<MCPCatalogPage, 'tools'> & { readonly tools: readonly MCPCatalogTool[] };

export interface MCPClientRequests {
  readonly mcpStatus: () => Promise<MCPStatusReply>;
  readonly mcpControl: (request: MCPControlRequest) => Promise<MCPServerState>;
  readonly mcpCatalog: (request: MCPCatalogRequest) => Promise<MCPCatalogView>;
}

const tool = (value: unknown, index: number): MCPCatalogTool => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed MCP catalog tools[${index}].`);
  return value as MCPCatalogTool;
};

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen). Only the tool descriptors, which an
// external server wrote, are checked.
export function mcpClientRequests(request: ClientRequest): MCPClientRequests {
  return {
    async mcpStatus() { return (await request('query', SchemaMCPStatus, {}, [SchemaMCPStatus], 60_000)) as MCPStatusReply; },
    async mcpControl(payload) {
      const reply = (await request('command', SchemaMCPControl, { ...payload }, [SchemaMCPControl], 60_000)) as MCPServerState;
      if (reply.name !== payload.server_name) throw new Error('MCP control reply names a different server.');
      return reply;
    },
    async mcpCatalog(payload) {
      const page = (await request('query', SchemaMCPCatalog, { ...payload }, [SchemaMCPCatalog], 60_000)) as MCPCatalogPage;
      if (page.server !== payload.server || page.offset !== payload.offset) throw new Error('MCP catalog reply does not match the requested server and offset.');
      return { ...page, tools: page.tools.map(tool) };
    },
  };
}
