/**
 * Page side of gormlin.browser.extensions.v1. Chrome's profile is the one record
 * of installed extensions, so every list here arrives from the host and replaces
 * the page's copy. The parsers are strict: a malformed host message throws, it is
 * never repaired into a plausible row.
 */
export const BROWSER_EXTENSIONS = 'gormlin.browser.extensions.v1';

export const MAX_EXTENSIONS = 256;
const MAX_ICON_URL = 1_000_000;
const MAX_TEXT = 4096;

export type ExtensionState = 'enabled' | 'disabled' | 'terminated' | 'blocklisted';
const STATES: readonly ExtensionState[] = ['enabled', 'disabled', 'terminated', 'blocklisted'];

export interface BrowserExtensionPayload {
  readonly id: string;
  readonly name: string;
  readonly version: string;
  readonly description: string;
  readonly state: ExtensionState;
  readonly icon_data_url: string;
  readonly has_options: boolean;
  readonly managed: boolean;
  readonly load_error: string;
}

export type ExtensionsAction = 'list' | 'pick_folder' | 'install' | 'set_enabled' | 'remove' | 'open_options';

export interface ExtensionsCommand {
  readonly action: ExtensionsAction;
  readonly folder?: string;
  readonly id?: string;
  readonly enabled?: boolean;
}

export interface ExtensionsReply {
  readonly action: ExtensionsAction;
  readonly extensions?: readonly BrowserExtensionPayload[];
  readonly extension?: BrowserExtensionPayload;
  readonly folder?: string;
  readonly cancelled?: boolean;
}

const invalid = (what: string): never => { throw new Error(`The host sent an incomplete extensions ${what}.`); };
const object = (value: unknown, what: string): Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : invalid(what);
const text = (value: unknown, what: string, max = MAX_TEXT): string => typeof value === 'string' && value.length <= max ? value : invalid(what);
const flag = (value: unknown, what: string): boolean => typeof value === 'boolean' ? value : invalid(what);

export function parseExtension(value: unknown): BrowserExtensionPayload {
  const x = object(value, 'row');
  const id = text(x.id, 'row', 128);
  const name = text(x.name, 'row', 512);
  if (id === '' || name === '') return invalid('row');
  const state = x.state as ExtensionState;
  if (!STATES.includes(state)) return invalid('row');
  const icon = text(x.icon_data_url, 'row', MAX_ICON_URL);
  if (icon !== '' && !icon.startsWith('data:image/')) return invalid('row');
  const loadError = x.load_error === undefined ? '' : text(x.load_error, 'row');
  return { id, name, version: text(x.version, 'row', 128), description: text(x.description, 'row'), state,
    icon_data_url: icon, has_options: flag(x.has_options, 'row'), managed: flag(x.managed, 'row'), load_error: loadError };
}

export function parseExtensionList(value: unknown): readonly BrowserExtensionPayload[] {
  if (!Array.isArray(value) || value.length > MAX_EXTENSIONS) return invalid('list');
  return value.map(parseExtension);
}

/** The pushed event: the full list, nothing else. */
export function parseExtensionsEvent(payload: unknown): readonly BrowserExtensionPayload[] {
  return parseExtensionList(object(payload, 'event').extensions);
}

const ACTIONS: readonly ExtensionsAction[] = ['list', 'pick_folder', 'install', 'set_enabled', 'remove', 'open_options'];

/** A reply must echo the action it answers and carry exactly what that action returns. */
export function parseExtensionsReply(payload: unknown, expected: ExtensionsAction): ExtensionsReply {
  const x = object(payload, 'reply');
  if (!ACTIONS.includes(x.action as ExtensionsAction) || x.action !== expected) return invalid('reply');
  switch (expected) {
    case 'list': return { action: expected, extensions: parseExtensionList(x.extensions) };
    case 'pick_folder': {
      const cancelled = x.cancelled === true;
      const folder = x.folder === undefined ? '' : text(x.folder, 'reply', 32768);
      if (cancelled === (folder !== '')) return invalid('reply');
      return { action: expected, folder, cancelled };
    }
    case 'install':
    case 'set_enabled': return { action: expected, extension: parseExtension(x.extension) };
    default: return { action: expected };
  }
}
