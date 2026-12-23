import type { AdminSection } from './AdminView';

/**
 * What "Search settings" finds in each section: the labels of the settings and
 * headings on that page, in the words the page shows. Search matches a
 * section's name or any of these; selecting the section then scrolls to the
 * first heading or label on the page that contains the query.
 */
export const ADMIN_SEARCH_KEYWORDS: Readonly<Record<AdminSection, readonly string[]>> = {
  general: ['Model defaults', 'Primary agent ID', 'Max tokens', 'Temperature', 'Default thinking level', 'Show thinking by default', 'Memory palace', 'Database directory', 'Default database', 'Embedding ollama URL', 'Embedding model', 'Embedding keep-alive', 'Embedding timeout', 'Browser', 'Homepage', 'Search engine', 'Sidebar width', 'Sidebar collapsed by default', 'Logging', 'Level', 'Format', 'File path', 'Retention budget', 'Thinking', 'Session', 'Default mode', 'Session token budget', 'Message history', 'Text size', 'Chat prose', 'Code', 'Context compaction', 'Display'],
  providers: ['Accounts', 'Add account', 'Provider', 'API key', 'Endpoint', 'Ollama', 'Pull a model', 'Models', 'Refresh models', 'Claude', 'Anthropic', 'OpenAI', 'Codex', 'Gemini', 'Payer', 'Plan credit', 'Shortname', 'Full input window', 'Image generation', 'Replace key', 'Remove'],
  agents: ['Standing agents', 'Name', 'Enabled', 'Standing', 'Soul', 'Role', 'Agent instructions', 'Runtime overrides', 'Model', 'Fallback models', 'Effort', 'Max tokens', 'Context window', 'Temperature', 'Personal Palace database', 'Heartbeat', 'Retire agent', 'New agent'],
  teamsChannels: ['Team channels', 'Teams', 'Channels'],
  sessions: ['Conversations', 'Resume', 'Session mode', 'Session token budget', 'Routes', 'Catalog'],
  memory: ['Memory Bank', 'Session orientation', 'Bootstrap', 'Profile', 'Role scope', 'Handoff', 'Databases', 'Create database', 'Recall', 'Semantic search', 'Index', 'Graph', 'Relationships', 'Memories', 'Archived'],
  tools: ['Editor executable', 'Editor arguments', 'Exec runtimes', 'Security', 'Sandbox', 'Egress', 'Permissions', 'Site permissions', 'Permission rules', 'Conversation grants', 'Agent sandboxes', 'Agent egress', 'Container runtime', 'Review attribution', 'Co-author', 'Registered tools'],
  secureBrowsing: ['Secure browsing', 'SSO', 'Single sign-on', 'Sign in', 'Sign out', 'Issuer', 'Client ID', 'Redirect URI', 'Entra', 'Roles', 'Reach', 'Origins'],
  integrations: ['Route pools', 'Pool', 'Fallback', 'Web search (Brave)', 'Brave API key', 'web_search', 'Use DuckDuckGo when Brave can\'t answer', 'Palace tool faces', 'Palace profiles', 'MCP servers', 'Discord', 'Skills directories', 'Providers observed'],
  credentials: ['Credential references', 'Add credential', 'Replace key', 'Remove', 'Secure storage', 'OAuth', 'API key'],
  diagnostics: ['Recent problems', 'Errors', 'Logs', 'Host diagnostics'],
  storage: ['Storage', 'Archive', 'Archived jobs', 'Archived conversations', 'Delete', 'Retention', 'Clean up', 'Run now', 'Disk space', 'Command jobs', 'Conversations', 'Transcripts'],
  usage: ['Request limits', 'Time limits', 'Money limits', 'Pricing', 'Ceilings', 'Attribution', 'Usage'],
  alerts: ['Notifications', 'Ceilings', 'Alert events', 'Channels'],
  runs: ['Holds', 'DAG', 'Runs', 'Worker controls', 'Stop diagnostics', 'Command jobs'],
};

export const sectionMatches = (label: string, section: AdminSection, query: string): boolean => {
  const needle = query.trim().toLocaleLowerCase();
  return needle === '' || label.toLocaleLowerCase().includes(needle)
    || ADMIN_SEARCH_KEYWORDS[section].some((keyword) => keyword.toLocaleLowerCase().includes(needle));
};

const TARGETS = 'h1, h2, h3, h4, legend, label, summary, dt';

/**
 * The first element on the page whose own text contains the query, or null.
 * A section kept mounted behind another (it holds unsaved edits) is hidden and skipped.
 */
export function findSearchTarget(root: ParentNode, query: string): HTMLElement | null {
  const needle = query.trim().toLocaleLowerCase();
  if (needle === '') return null;
  for (const element of Array.from(root.querySelectorAll<HTMLElement>(TARGETS))) {
    if (element.closest('[hidden]') !== null) continue;
    if ((element.textContent ?? '').toLocaleLowerCase().includes(needle)) return element;
  }
  return null;
}
