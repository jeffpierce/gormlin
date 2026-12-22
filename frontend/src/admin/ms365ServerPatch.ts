import type { MCPServerItemPatch, MCPServerPatch, MCPServerView } from '../bridge/generated/config.gen';
import type { MS365Status } from '../bridge/ms365Client';

/**
 * The one-server MCP patch for the preset's "ms365" entry: an edit when a server with that name is saved,
 * otherwise an add. No other server is sent, so nothing saved elsewhere is touched (gormlin:189). The edit
 * omits environment, so the host keeps that server's saved literal values, and carries a saved shared choice.
 */
export function teamsServerItem(current: readonly MCPServerView[], server: MS365Status['server']): MCPServerItemPatch {
  const saved = current.find((view) => view.name === server.name);
  const kept = saved?.shared === undefined ? server : { ...server, shared: saved.shared };
  return { op: saved ? 'edit' : 'add', name: server.name, server: kept as MCPServerPatch };
}
