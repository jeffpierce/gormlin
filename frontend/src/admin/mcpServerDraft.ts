import type { MCPServerPatch, MCPServerView } from '../bridge/configClient';

/** One MCP server row as the editor holds it. A row is saved, saved with local edits, or new (not saved yet). */
export interface Draft extends Omit<MCPServerView, 'arguments' | 'environment_from' | 'header_environment'> {
  readonly draftKey: string; readonly argumentsText: string; readonly environmentFromText: string; readonly headersText: string; readonly urlEdited: boolean;
}

export const toDraft = (server: MCPServerView, draftKey: string): Draft => ({
  ...server, draftKey, argumentsText: (server.arguments ?? []).join('\n'),
  environmentFromText: Object.entries(server.environment_from ?? {}).map(([key, value]) => `${key}=${value}`).join('\n'),
  headersText: Object.entries(server.header_environment ?? {}).map(([key, value]) => `${key}=${value}`).join('\n'), urlEdited: false,
});

export const blankDraft = (): Draft => ({ draftKey: crypto.randomUUID(), name: '', enabled: false, transport: 'stdio', command: '', argumentsText: '',
  working_directory: '', url: '', environmentFromText: '', headersText: '', bearer_token_environment: '', environment_keys: [], url_redacted: false, urlEdited: false });

export const sameDraft = (a: Draft | undefined, b: Draft | undefined): boolean => JSON.stringify(a) === JSON.stringify(b);

function pairs(raw: string, label: string): Record<string, string> {
  const out: Record<string, string> = Object.create(null) as Record<string, string>;
  if (!raw) return out;
  for (const line of raw.split(/\r?\n/)) {
    const split = line.indexOf('='); const key = split < 0 ? '' : line.slice(0, split); const value = split < 0 ? '' : line.slice(split + 1);
    if (!key || key.trim() !== key || !value || value.trim() !== value) throw new Error(`${label} entries must be exact name=value pairs, one per line.`);
    if (Object.prototype.hasOwnProperty.call(out, key)) throw new Error(`${label} names ${JSON.stringify(key)} twice.`);
    out[key] = value;
  }
  return out;
}

/**
 * The whole new value of ONE server, for its add or edit item patch. Hidden tools, read-only and shared are not edited
 * in this panel, so an edit carries the values saved right now. Literal environment values are never sent: the host keeps the
 * saved ones on an edit (MCPServerItemPatch).
 */
export function serverPatch(row: Draft, saved: Draft | undefined): MCPServerPatch {
  const readOnly = saved ? saved.read_only : row.read_only; const hidden = saved ? saved.hidden_tools : row.hidden_tools;
  const shared = saved ? saved.shared : row.shared;
  const common = { name: row.name, enabled: row.enabled, transport: row.transport,
    read_only: readOnly, ...(shared !== undefined ? { shared } : {}), ...(hidden !== undefined ? { hidden_tools: [...hidden] } : {}) };
  if (row.transport === 'stdio') return { ...common, command: row.command ?? '', arguments: row.argumentsText === '' ? [] : row.argumentsText.split(/\r?\n/),
    ...(row.working_directory ? { working_directory: row.working_directory } : {}), environment_from: pairs(row.environmentFromText, 'Environment sources'),
    ...(row.sandbox ? { sandbox: row.sandbox.mode === 'container' ? { mode: 'container', image: row.sandbox.image ?? '' } : { mode: 'os' } } : {}) };
  return { ...common, url: row.url ?? '', header_environment: pairs(row.headersText, 'Header sources'),
    ...(row.bearer_token_environment ? { bearer_token_environment: row.bearer_token_environment } : {}),
    ...(saved && row.url_redacted && !row.urlEdited ? { preserve_url: true } : {}) };
}
