// The optional runtime keys of an agent_def body (Go: standingagent
// agent_def_decode_fields.go). An empty draft value means "inherit the General
// default" and writes no line; thinking and thinkingLevel are left as written.
export interface AgentRuntimeDraft {
  readonly model: string;
  readonly fallbacks: string;
  readonly effort: string;
  readonly maxTokens: string;
  readonly contextWindow: string;
  readonly temperature: string;
  readonly database: string;
}
export const BLANK_RUNTIME: AgentRuntimeDraft = { model: '', fallbacks: '', effort: '', maxTokens: '', contextWindow: '', temperature: '', database: '' };
export const RUNTIME_KEYS = ['model', 'fallbacks', 'effort', 'maxTokens', 'contextWindow', 'temperature', 'database'] as const;

const bareKey = (line: string): string => (line.split(':', 1)[0] ?? '').trim().replace(/\[\d*\]$/, '');
const unquote = (raw: string): string => {
  const value = raw.trim();
  return value.startsWith('"') ? (JSON.parse(value) as string) : value;
};
const splitQuoted = (raw: string): string[] => {
  const parts: string[] = []; let start = 0; let quoted = false; let escaped = false;
  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (escaped) escaped = false; else if (quoted && ch === '\\') escaped = true; else if (ch === '"') quoted = !quoted;
    else if (ch === ',' && !quoted) { parts.push(raw.slice(start, i)); start = i + 1; }
  }
  parts.push(raw.slice(start));
  return parts;
};

/** Reads the runtime keys back out of an agent_def body for the editor. */
export function readAgentRuntime(content: string): AgentRuntimeDraft {
  const found: Record<string, string> = {};
  for (const line of content.split('\n')) {
    const key = bareKey(line);
    if (!(RUNTIME_KEYS as readonly string[]).includes(key)) continue;
    const raw = line.slice(line.indexOf(':') + 1).trim();
    found[key] = key === 'fallbacks' ? (raw === '' ? [] : splitQuoted(raw).map(unquote)).join('\n') : unquote(raw);
  }
  return { ...BLANK_RUNTIME, ...found };
}

/** One cause string when the host would refuse a draft value, else null: the agent_def decode
 * (standingagent DecodeAgentDef: integers up to 2^53-1, a database of at most 256 UTF-8 bytes) or
 * the turn's request settings (seam CaptureAcceptedModelRequestSettingsPool: positive token counts,
 * temperature from 0 to 2). */
export function runtimeProblem(draft: AgentRuntimeDraft): string | null {
  const whole = (label: string, value: string): string | null =>
    value.trim() === '' || (/^[0-9]+$/.test(value.trim()) && Number.isSafeInteger(Number(value)) && Number(value) >= 1) ? null : `${label} must be empty (inherit) or a whole number of 1 or more.`;
  const text = (label: string, value: string): string | null => /[\u0000-\u001f]/.test(value.replace(/\n/g, '')) ? `${label} must not contain control characters.` : null;
  const temperature = draft.temperature.trim();
  return whole('Max tokens', draft.maxTokens) ?? whole('Context window', draft.contextWindow)
    ?? (temperature !== '' && (!Number.isFinite(Number(temperature)) || Number(temperature) < 0 || Number(temperature) > 2) ? 'Temperature must be empty (inherit) or a number from 0 to 2.' : null)
    ?? text('Model', draft.model) ?? text('Effort', draft.effort) ?? text('Database', draft.database)
    ?? (new TextEncoder().encode(draft.database.trim()).length > 256 ? 'Database must be at most 256 bytes (UTF-8).' : null);
}

/** The agent_def lines for the non-empty runtime values, in decode order. */
export function runtimeLines(draft: AgentRuntimeDraft): string[] {
  const lines: string[] = [];
  const text = (key: string, value: string) => { if (value.trim() !== '') lines.push(`${key}: ${JSON.stringify(value.trim())}`); };
  const number = (key: string, value: string) => { if (value.trim() !== '') lines.push(`${key}: ${Number(value)}`); };
  text('model', draft.model);
  const fallbacks = draft.fallbacks.split('\n').map((item) => item.trim()).filter((item) => item !== '');
  if (fallbacks.length > 0) lines.push(`fallbacks[${fallbacks.length}]: ${fallbacks.map((item) => JSON.stringify(item)).join(',')}`);
  text('effort', draft.effort); number('maxTokens', draft.maxTokens); number('contextWindow', draft.contextWindow);
  number('temperature', draft.temperature); text('database', draft.database);
  return lines;
}
