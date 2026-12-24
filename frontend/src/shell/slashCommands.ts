import catalog from '../../../contracts/catalog/slash-commands.v1.json';

/** One row of contracts/catalog/slash-commands.v1.json, the only definition of the chat slash commands (the host reads the same file). */
export interface SlashCommand {
  readonly text: string;
  readonly description: string;
  readonly handler: 'host' | 'frontend';
  /** The command prefixes a message typed after it: choosing it inserts the text plus a space. */
  readonly takes_message?: boolean;
  readonly common: boolean;
  readonly run_on_enter: boolean;
}

export const SLASH_COMMANDS: readonly SlashCommand[] = catalog.commands as readonly SlashCommand[];
export const SLASH_COMMON_LIMIT = 5;

/** The row shown last in the short list; choosing it lists every command. */
export const SLASH_ALL_ROW = 'all' as const;
export type SlashRow = SlashCommand | typeof SLASH_ALL_ROW;

/** The menu is wanted only while the draft is "/" at position 0 followed by no space or newline. */
export function slashPrefix(draft: string): string | null {
  return /^\/[^\s]*$/.test(draft) ? draft.toLowerCase() : null;
}

export function slashRows(draft: string, showAll: boolean): readonly SlashRow[] {
  const prefix = slashPrefix(draft);
  if (prefix === null) return [];
  const matches = SLASH_COMMANDS.filter((command) => command.text.startsWith(prefix));
  if (matches.length === 0) return [];
  if (showAll) return matches;
  const common = matches.filter((command) => command.common).slice(0, SLASH_COMMON_LIMIT);
  // No common command matches what was typed: the matches are already the short list, and an All row would hide them.
  return common.length === 0 ? matches : [...common, SLASH_ALL_ROW];
}

/** The shell runs this text itself and never sends it to the agent, so it needs no model. */
export function runsInShell(text: string): boolean {
  return SLASH_COMMANDS.some((command) => command.handler === 'frontend' && command.text === text.trim());
}

/** The draft text choosing a command inserts; a command that takes a message gets a trailing space. */
export function slashInsertText(command: SlashCommand): string {
  return command.takes_message ? `${command.text} ` : command.text;
}

export function slashRowName(row: SlashRow): string {
  return row === SLASH_ALL_ROW ? `All commands (${SLASH_COMMANDS.length})` : `${row.text}: ${row.description}`;
}
