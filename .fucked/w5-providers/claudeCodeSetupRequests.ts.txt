/**
 * Page side of contracts/catalog/claude-code-setup.v1.md.
 *
 * The install's consent is checked against INSTALL_COMMAND_LINE here as well as
 * in the host, so a page that drifted from the contract fails before a process
 * is started rather than after. Sign-in sends only a command identity; the host
 * resolves the installed executable and argv at use.
 *
 * Progress events arrive on the same schema and correlation as the install
 * command. The page never sees a correlation id, so this module subscribes to
 * the client's event stream and filters by the command_id the caller minted.
 */
import {
  CLAUDE_CODE_INSTALL, CLAUDE_CODE_SIGNIN, INSTALL_COMMAND_LINE, INSTALL_STATES, SIGN_IN_RESOLVED_FROM, SIGN_IN_STATES,
  type ConsentedCommand, type InstallReply, type InstallState, type SignInCommand, type SignInReply, type SignInResolvedFrom, type SignInState,
} from './claudeCodeSetupWire';
import { asRefusalCause } from './refusalCause';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
/** One inbound event as the client fans it out. Payload is untrusted until parsed. */
export type SchemaEvent = { readonly schema_version: string; readonly correlation_id: string; readonly payload: ObjectValue };
type SubscribeEvents = (listener: (event: SchemaEvent) => void) => () => void;

/** The install's own admission bound is ten minutes; this waits past it so a wedged host is a timeout here too, not a lost reply. */
const INSTALL_DEADLINE_MS = 11 * 60_000;
/** The local launch is bounded; the user's time in the terminal is outside the deadline. */
const SIGN_IN_DEADLINE_MS = 70_000;

const invalid = (): never => { throw new Error('The host returned an incomplete Claude Code setup observation. Read it again.'); };
const object = (value: unknown): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : invalid();
const text = (value: unknown, max = 2048): string => typeof value === 'string' && value.length > 0 && value.length <= max ? value : invalid();
const optionalText = (value: unknown, max = 2048): string | undefined => value === undefined || value === '' ? undefined : text(value, max);
const count = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) ? value : invalid();
const flag = (value: unknown): boolean => typeof value === 'boolean' ? value : invalid();
const date = (value: unknown): string => { const result = text(value, 64); return Number.isNaN(Date.parse(result)) ? invalid() : result; };

/**
 * A cause rides on a refusal only. The host posts a terminal 'failed' PROGRESS
 * event with no cause (the reply carries it), so a missing cause on a failed
 * record is valid; a cause on any other state is not.
 */
function cause(value: unknown, state: string): ReturnType<typeof asRefusalCause> {
  if (value === undefined || value === '') return undefined;
  const parsed = asRefusalCause(value);
  if (parsed === undefined || state !== 'failed') return invalid();
  return parsed;
}

export function parseInstall(value: unknown): InstallReply {
  const reply = object(value);
  if (reply.schema_version !== CLAUDE_CODE_INSTALL) return invalid();
  const state = reply.state as InstallState;
  if (!INSTALL_STATES.includes(state)) return invalid();
  const commandLine = text(reply.command_line, 512);
  // The host runs one fixed line; a reply naming a different one is not this contract's.
  if (commandLine !== INSTALL_COMMAND_LINE) return invalid();
  return { schema_version: CLAUDE_CODE_INSTALL, command_id: text(reply.command_id, 128), state,
    command_line: commandLine, exit_code: count(reply.exit_code), claude_found: flag(reply.claude_found),
    duration_ms: count(reply.duration_ms), observed_at: date(reply.observed_at),
    ...(optionalText(reply.npm_path) === undefined ? {} : { npm_path: optionalText(reply.npm_path) as string }),
    ...(optionalText(reply.claude_path) === undefined ? {} : { claude_path: optionalText(reply.claude_path) as string }),
    ...(cause(reply.cause_type, state) === undefined ? {} : { cause_type: cause(reply.cause_type, state) }) };
}

export function parseSignIn(value: unknown): SignInReply {
  const reply = object(value);
  if (reply.schema_version !== CLAUDE_CODE_SIGNIN) return invalid();
  const state = reply.state as SignInState;
  if (!SIGN_IN_STATES.includes(state)) return invalid();
  const resolvedFrom = reply.resolved_from === undefined || reply.resolved_from === '' ? undefined : reply.resolved_from as SignInResolvedFrom;
  if (resolvedFrom !== undefined && !SIGN_IN_RESOLVED_FROM.includes(resolvedFrom)) return invalid();
  // A resolved line and how it was resolved are one observation: neither half stands alone.
  const commandLine = optionalText(reply.command_line, 4096);
  if ((commandLine === undefined) !== (resolvedFrom === undefined)) return invalid();
  if (state === 'launched' && commandLine === undefined) return invalid();
  return { schema_version: CLAUDE_CODE_SIGNIN, state, observed_at: date(reply.observed_at),
    ...(optionalText(reply.command_id, 128) === undefined ? {} : { command_id: optionalText(reply.command_id, 128) as string }),
    ...(commandLine === undefined ? {} : { command_line: commandLine }),
    ...(resolvedFrom === undefined ? {} : { resolved_from: resolvedFrom }),
    ...(optionalText(reply.claude_path) === undefined ? {} : { claude_path: optionalText(reply.claude_path) as string }),
    ...(cause(reply.cause_type, state) === undefined ? {} : { cause_type: cause(reply.cause_type, state) }) };
}

export function claudeCodeSetupRequests(request: Request, subscribeEvents: SubscribeEvents) {
  return {
    /**
     * Install Claude Code through npm, once, on the consent the screen showed.
     * onState is called with every progress record the host posts for this
     * command_id, so the row a person watches is the host's own observation and
     * never an assumption about how far the install has got.
     */
    async installClaudeCode(input: ConsentedCommand, onState?: (record: InstallReply) => void): Promise<InstallReply> {
      if (input.consented_command_line !== INSTALL_COMMAND_LINE) {
        throw new Error('Installing Claude Code requires consent naming the exact command line the screen showed.');
      }
      const stop = subscribeEvents((event) => {
        if (event.schema_version !== CLAUDE_CODE_INSTALL || onState === undefined) return;
        let record: InstallReply;
        // A malformed event is dropped, never rendered: the awaited reply is the authority on the outcome.
        try { record = parseInstall(event.payload); } catch { return; }
        if (record.command_id === input.command_id) onState(record);
      });
      try {
        const reply = parseInstall(await request('command', CLAUDE_CODE_INSTALL,
          { command_id: input.command_id, consented_command_line: input.consented_command_line },
          [CLAUDE_CODE_INSTALL], INSTALL_DEADLINE_MS));
        if (reply.command_id !== input.command_id) return invalid();
        return reply;
      } finally { stop(); }
    },

    /**
     * Launch the sign-in in a visible terminal the user completes themselves.
     * The reply says the process was launched and nothing more; the outcome is
     * learned by reading credential discovery again.
     */
    async launchClaudeCodeSignIn(input: SignInCommand): Promise<SignInReply> {
      const reply = parseSignIn(await request('command', CLAUDE_CODE_SIGNIN,
        { command_id: input.command_id },
        [CLAUDE_CODE_SIGNIN], SIGN_IN_DEADLINE_MS));
      if (reply.command_id !== input.command_id) return invalid();
      return reply;
    },
  };
}
