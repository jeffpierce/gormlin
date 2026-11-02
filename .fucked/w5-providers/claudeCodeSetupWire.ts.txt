/**
 * Wire shape for contracts/catalog/claude-code-setup.v1.md.
 * Mirrors internal/bridge/route_claude_code.go and route_claude_code_signin.go.
 *
 * These two commands exist because of Jeff's ruling of 2026-09-21 12:49: the
 * Claude subscription route is the Claude Code sign-in file, so when nobody is
 * signed in the app offers to install the CLI through npm and then launch its
 * sign-in. Installation uses explicit consent for its fixed command; sign-in is
 * a direct operator action whose executable and argv are resolved by the host.
 *
 * The install's consent remains a request field; sign-in sends only an identity.
 *
 * Neither command reads, holds or logs the credential the CLI writes, and
 * neither observes whether anyone signed in. A page learns an outcome by
 * reading gormlin.credential-discovery.v1 again: the claude-executable row
 * answers an install, the claude-signin-file row answers a sign-in.
 */
import { Schema } from './schemaNames';
import type { RefusalCause } from './refusalCause';

export const CLAUDE_CODE_INSTALL = Schema.ClaudeCodeInstall;
export const CLAUDE_CODE_SIGNIN = Schema.ClaudeCodeSignIn;

/**
 * The one command line the install ever runs, and the single authoritative
 * string this page may display as consent. It mirrors
 * internal/claudecode.InstallCommandLine; the bridge compares the consent
 * against that constant and refuses a mismatch with policy-hold.
 */
export const INSTALL_COMMAND_LINE = 'npm install -g @anthropic-ai/claude-code';

/** starting -> running -> done | failed. A state word for a glyph+word row, never a narration. */
export type InstallState = 'starting' | 'running' | 'done' | 'failed';
export const INSTALL_STATES: readonly InstallState[] = ['starting', 'running', 'done', 'failed'];

/**
 * 'launched' asserts exactly one thing: the visible launcher was invoked. It is
 * never a claim that anyone signed in or that the route now works.
 */
export type SignInState = 'launched' | 'failed';
export const SIGN_IN_STATES: readonly SignInState[] = ['launched', 'failed'];

/**
 * How the sign-in invocation was decided. 'cli-help' is the stronger claim -
 * this machine's installed CLI advertised a `login` subcommand in its own help
 * output. 'documented-first-run' is the weaker one - it did not, so the CLI is
 * launched and signs the user in itself. A surface must not upgrade the weaker
 * claim to the stronger one.
 */
export type SignInResolvedFrom = 'cli-help' | 'documented-first-run';
export const SIGN_IN_RESOLVED_FROM: readonly SignInResolvedFrom[] = ['cli-help', 'documented-first-run'];

/** Installation takes consent; sign-in sends only the host-generated command identity. */
export interface ConsentedCommand {
  readonly command_id: string;
  readonly consented_command_line: string;
}

/** Sign-in sends only a caller-generated command identity. */
export interface SignInCommand {
  readonly command_id: string;
}

/**
 * One install observation. It carries no command output: a package manager's
 * stdout is arbitrary text, so the exit code and the program this host can now
 * see are the whole observation. A progress event carries `state` and the
 * identity fields and leaves the rest zero.
 *
 * claude_found / claude_path are the RE-OBSERVED prerequisite row after the
 * run - the program this host can now see, not the exit code alone.
 */
export interface InstallReply {
  readonly schema_version: typeof CLAUDE_CODE_INSTALL;
  readonly command_id: string;
  readonly state: InstallState;
  readonly command_line: string;
  readonly exit_code: number;
  readonly npm_path?: string;
  readonly claude_path?: string;
  readonly claude_found: boolean;
  readonly duration_ms: number;
  readonly cause_type?: RefusalCause;
  readonly observed_at: string;
}

/**
 * The launch observation may include the host-resolved invocation. It remains
 * separate from evidence that the operator completed sign-in.
 */
export interface SignInReply {
  readonly schema_version: typeof CLAUDE_CODE_SIGNIN;
  readonly command_id?: string;
  readonly state: SignInState;
  readonly command_line?: string;
  readonly resolved_from?: SignInResolvedFrom;
  readonly claude_path?: string;
  readonly cause_type?: RefusalCause;
  readonly observed_at: string;
}
