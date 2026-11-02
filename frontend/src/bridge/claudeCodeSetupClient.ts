/**
 * Page side of contracts/catalog/claude-code-setup.v1.md.
 *
 * Install takes the exact command line the screen showed as consent (the host
 * refuses any other); sign-in sends only a command identity and the host
 * resolves the executable and argv. Progress events arrive on the install
 * schema and correlation; the page never sees a correlation id, so this module
 * subscribes to the client's event stream and filters by the command_id the
 * caller minted. Types are generated from Go (go run ./tools/wiregen).
 */
import { ClaudeCodeInstallSchema, ClaudeCodeSignInSchema } from './generated/providers.gen';
import type {
  ClaudeCodeInstallCommand, ClaudeCodeInstallReply, ClaudeCodeSignInCommand, ClaudeCodeSignInReply,
} from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

/** One inbound event as the client fans it out. */
export type SchemaEvent = { readonly schema_version: string; readonly correlation_id: string; readonly payload: Record<string, unknown> };
type SubscribeEvents = (listener: (event: SchemaEvent) => void) => () => void;

/** The install's own admission bound is ten minutes; this waits past it so a wedged host is a timeout here too, not a lost reply. */
const INSTALL_DEADLINE_MS = 11 * 60_000;
/** The local launch is bounded; the user's time in the terminal is outside the deadline. */
const SIGN_IN_DEADLINE_MS = 70_000;

export interface ClaudeCodeSetupClient {
  /** Install Claude Code through npm once, on the consent the screen showed. onState gets every progress record for this command_id. */
  readonly installClaudeCode: (input: ClaudeCodeInstallCommand, onState?: (record: ClaudeCodeInstallReply) => void) => Promise<ClaudeCodeInstallReply>;
  /** Launch the sign-in in a visible terminal. The reply says it was launched and nothing more; read credential discovery for the outcome. */
  readonly launchClaudeCodeSignIn: (input: ClaudeCodeSignInCommand) => Promise<ClaudeCodeSignInReply>;
}

export function claudeCodeSetupRequests(request: ClientRequest, subscribeEvents: SubscribeEvents): ClaudeCodeSetupClient {
  return {
    async installClaudeCode(input, onState) {
      const stop = subscribeEvents((event) => {
        if (event.schema_version !== ClaudeCodeInstallSchema || onState === undefined) return;
        const record = event.payload as unknown as ClaudeCodeInstallReply;
        if (record.command_id === input.command_id) onState(record);
      });
      try {
        return (await request('command', ClaudeCodeInstallSchema, { ...input }, [ClaudeCodeInstallSchema], INSTALL_DEADLINE_MS)) as ClaudeCodeInstallReply;
      } finally { stop(); }
    },
    async launchClaudeCodeSignIn(input) {
      return (await request('command', ClaudeCodeSignInSchema, { ...input }, [ClaudeCodeSignInSchema], SIGN_IN_DEADLINE_MS)) as ClaudeCodeSignInReply;
    },
  };
}
