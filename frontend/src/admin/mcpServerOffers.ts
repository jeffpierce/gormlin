import type { MCPServerState } from '../bridge/mcpClient';
import { formatBytes } from '../browser/browserDownloadsState';

const counted = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;

/** One short line naming what a connected server offers its agents besides tools; empty when it offers nothing more. */
export function offersLine(state: MCPServerState | undefined): string {
  if (state?.state !== 'connected') return '';
  const parts: string[] = [];
  if (state.instructions_bytes) parts.push(`its own instructions (${formatBytes(state.instructions_bytes)})`);
  if (state.prompt_count) parts.push(counted(state.prompt_count, 'prompt', 'prompts'));
  if (state.resource_count) parts.push(counted(state.resource_count, 'resource', 'resources'));
  if (state.resource_template_count) parts.push(counted(state.resource_template_count, 'resource template', 'resource templates'));
  if (parts.length === 0) return '';
  const list = parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`;
  return `Also offers ${list}.`;
}
