export interface MCPServerState {
  readonly name: string; readonly transport: string; readonly saved_enabled: boolean; readonly runtime_enabled: boolean;
  readonly state: string; readonly generation: number; readonly config_revision: number; readonly catalog_count: number;
  readonly catalog_stale: boolean; readonly cause?: string; readonly stderr_tail?: string; readonly observed_at: string;
  readonly resolved_command?: string; readonly process_id?: number; readonly protocol_version?: string;
}
export interface MCPStatusReply { readonly servers: readonly MCPServerState[]; readonly observed_at: string }
export interface MCPControlRequest { readonly action: 'enable' | 'disable' | 'reconnect'; readonly server_name: string }
export interface MCPCatalogRequest { readonly server: string; readonly offset: number; readonly refresh?: boolean }
export interface MCPCatalogPage {
  readonly server: string; readonly tool_count: number; readonly offset: number; readonly returned_count: number;
  readonly catalog_bytes: number; readonly omitted_count: number; readonly next_offset: number | null;
  readonly truncated: boolean; readonly tools: readonly Readonly<Record<string, unknown>>[];
}
export interface MCPClientRequests {
  readonly mcpStatus: () => Promise<MCPStatusReply>;
  readonly mcpControl: (request: MCPControlRequest) => Promise<MCPServerState>;
  readonly mcpCatalog: (request: MCPCatalogRequest) => Promise<MCPCatalogPage>;
}
