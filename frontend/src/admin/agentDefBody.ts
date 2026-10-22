import type { PalaceInstructionRef } from '../bridge/palaceWire';

const fields = new Set(['name', 'enabled', 'standing', 'instructions', 'persona', 'role', 'model', 'maxTokens', 'contextWindow', 'temperature', 'thinking', 'thinkingLevel', 'effort']);
const maxContextWindow = 9007199254740991n;
const toonNumber = /^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$/;
type Block = { key: string; lines: string[] };
export interface AgentDefForm {
  name: string; enabled: boolean; standing: boolean; instructions: string; model: string;
  contextWindow: string;
  persona: PalaceInstructionRef | null; role: PalaceInstructionRef | null;
}

export function validContextWindow(value: string): boolean {
  const raw = value.trim();
  if (!raw) return true;
  if (!/^\d+$/.test(raw) || raw.length > 16) return false;
  const tokens = BigInt(raw);
  return tokens > 0n && tokens <= maxContextWindow;
}

function normalizeContextWindow(raw: string): string {
  if (!toonNumber.test(raw)) return raw;
  const parsed = Number(raw);
  return Number.isSafeInteger(parsed) && parsed > 0 ? BigInt(parsed).toString() : raw;
}

function contextWindowValue(block: Block | undefined): string {
  if (!block) return '';
  const raw = block.lines[0].slice(block.lines[0].indexOf(':') + 1).trimStart();
  return raw.startsWith('"') ? raw : normalizeContextWindow(scalar(block, ''));
}

function blocks(body: string): Block[] {
  const out: Block[] = []; const seen = new Set<string>();
  for (const line of body.split(/\r?\n/)) {
    if (!line.trim()) continue;
    if (line.startsWith('  ')) {
      if (!out.length || !['persona', 'role'].includes(out[out.length - 1].key)) throw new Error('Agent definition has unexpected indentation.');
      out[out.length - 1].lines.push(line); continue;
    }
    if (/^\s/.test(line)) throw new Error('Agent definition has unexpected indentation.');
    const match = /^([A-Za-z][A-Za-z0-9]*(?:\[\d+\])?):(?: (.*))?$/.exec(line);
    if (!match) throw new Error('Agent definition has a malformed field.');
    const key = match[1].startsWith('fallbacks[') ? 'fallbacks' : match[1];
    if (!fields.has(key) && key !== 'fallbacks') throw new Error(`Unsupported agent definition field: ${key}.`);
    if (seen.has(key)) throw new Error(`Duplicate agent definition field: ${key}.`);
    seen.add(key); out.push({ key, lines: [line] });
  }
  return out;
}
function scalar(block: Block | undefined, fallback: string): string {
  if (!block) return fallback;
  const raw = block.lines[0].slice(block.lines[0].indexOf(':') + 1).trimStart();
  if (raw.startsWith('"')) {
    try { const value: unknown = JSON.parse(raw); if (typeof value === 'string') return value; } catch { /* surfaced below */ }
    throw new Error(`Malformed quoted ${block.key} in Palace agent definition.`);
  }
  return raw;
}
function reference(block: Block | undefined): PalaceInstructionRef | null {
  if (!block) return null;
  const values = new Map<string, string>();
  for (const line of block.lines.slice(1)) {
    const match = /^  (database|memory_id|digest): (.*)$/.exec(line);
    if (!match || values.has(match[1])) throw new Error(`Malformed ${block.key} source reference.`);
    values.set(match[1], match[2].startsWith('"') ? JSON.parse(match[2]) as string : match[2]);
  }
  const id = Number(values.get('memory_id'));
  if (!values.get('database') || !Number.isSafeInteger(id) || id <= 0 || !/^[0-9a-f]{64}$/.test(values.get('digest') ?? '')) throw new Error(`Malformed ${block.key} source reference.`);
  return { database: values.get('database')!, memory_id: id, digest: values.get('digest')! };
}
export function readAgentDef(body: string): AgentDefForm {
  const map = new Map(blocks(body).map((block) => [block.key, block]));
  const enabled = scalar(map.get('enabled'), 'false'); const standing = scalar(map.get('standing'), 'false');
  if (!['true', 'false'].includes(enabled) || !['true', 'false'].includes(standing)) throw new Error('Agent enabled and standing values must be true or false.');
  return { name: scalar(map.get('name'), ''), enabled: enabled === 'true', standing: standing === 'true',
    instructions: scalar(map.get('instructions'), ''), model: scalar(map.get('model'), ''),
    contextWindow: contextWindowValue(map.get('contextWindow')),
    persona: reference(map.get('persona')), role: reference(map.get('role')) };
}
const refLines = (key: string, ref: PalaceInstructionRef | null): string[] => ref ? [
  `${key}:`, `  database: ${quote(ref.database)}`, `  memory_id: ${ref.memory_id}`, `  digest: ${ref.digest}`,
] : [];
const quote = (value: string): string => JSON.stringify(value).replace(/\\b/g, '\\u0008').replace(/\\f/g, '\\u000c');
export function writeAgentDef(source: string, form: AgentDefForm): string {
  const changes = new Map<string, string[]>([
    ['name', [`name: ${quote(form.name)}`]],
    ['enabled', [`enabled: ${form.enabled}`]],
    ['standing', [`standing: ${form.standing}`]],
    ['instructions', [`instructions: ${quote(form.instructions)}`]],
    ['model', form.model.trim() ? [`model: ${quote(form.model.trim())}`] : []],
    ['contextWindow', form.contextWindow.trim() ? [`contextWindow: ${/^\d+$/.test(form.contextWindow.trim()) && form.contextWindow.trim().length <= 16 ? BigInt(form.contextWindow.trim()).toString() : form.contextWindow.trim()}`] : []],
    ['persona', refLines('persona', form.persona)], ['role', refLines('role', form.role)],
  ]);
  const out: string[] = [];
  for (const block of blocks(source)) { out.push(...(changes.get(block.key) ?? block.lines)); changes.delete(block.key); }
  for (const lines of changes.values()) out.push(...lines);
  return out.join('\n') + '\n';
}
