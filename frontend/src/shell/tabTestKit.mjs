// Loads shell .ts modules for node tests with their imports swapped for small stand-ins, so the tab restore,
// open and recovery code runs without the browser, React or the host. Not a test file itself.
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const asURL = (code) => `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;

/** Transpiles shell/<file> and rebinds each quoted import name in `imports` to the given module URL. */
export async function load(file, imports = {}) {
  const source = await readFile(new URL(file, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return asURL(code);
}

/** uiEvents the code under test emitted through attachEvent, in order. */
export const events = () => globalThis.__tabEvents ??= [];
export const resetEvents = () => { globalThis.__tabEvents = []; };

export const stubs = {
  attachTimeline: asURL(`export function attachEvent(client, ready, event, fields = {}, conversationId) {
    (globalThis.__tabEvents ??= []).push({ event, fields, conversationId }); }
  export function markReady() { return 0; }`),
  transcriptModel: asURL('export const typedErrorOf = (error) => (error && error.typed) || null;'),
  reconnectController: asURL(`export class ReconnectFailure extends Error { constructor(kind, message) { super(message); this.kind = kind; } }`),
  // Same shape and the same two rules as conversationControllerState.ts, reduced to what the tab code reads.
  controllerState: asURL(`export const bootCoordinate = (ready) => ({ conversation_id: ready.conversation_id });
  export const newController = (coordinate, attachment, title) => ({ id: coordinate.conversation_id, title, coordinate, attachment,
    hydrated: false, messages: [], operations: [], liveOperations: [], signal: null, unread: 0, muted: false, stale: null });
  export function hasActiveConversationWork(item) {
    if (!item) return false;
    const waits = new Set(item.liveOperations.filter((o) => o.state === 'operator_wait').map((o) => o.operation_id));
    return item.operations.some((o) => ['requested', 'pending', 'cancelling'].includes(o.state) || (o.state === 'held' && o.operationId !== null && waits.has(o.operationId)));
  }`),
};

export const typed = (code, message) => Object.assign(new Error(message), { typed: { code, message } });
