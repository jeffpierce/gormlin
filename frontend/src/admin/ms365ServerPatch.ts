import type { MCPServerPatch, MCPServerView } from '../bridge/configClient';
import type { MS365Status } from '../bridge/ms365Client';

/**
 * The whole-list MCP patch with the preset's "ms365" entry added or replaced.
 * Other servers keep their literal environment because their patch omits it.
 */
export function upsertTeamsServer(current: readonly MCPServerView[], server: MS365Status['server']): MCPServerPatch[] {
  const others: MCPServerPatch[] = current.filter((view) => view.name !== server.name).map((view) => {
    const { environment_keys: _keys, url_redacted: redacted, ...rest } = view;
    return { ...rest, ...(redacted ? { preserve_url: true } : {}) } as MCPServerPatch;
  });
  return [...others, server as MCPServerPatch];
}
