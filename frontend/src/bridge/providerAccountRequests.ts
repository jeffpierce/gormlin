/**
 * gormlin.provider.account.update.v1 and gormlin.provider.account.signin.v1:
 * the Admin Save for one already-enrolled account (disable, enable, remove,
 * replace its key) and the per-account vendor sign-in launch. A replace_key
 * command carries the new key exactly once; nothing here keeps or echoes it.
 */
import type { ProviderTopologyPayload } from './providerAdminWire';
import { parseProviderTopology } from './providerAdminRequests';
import { parseCompatProbe, type CompatProbeReport } from './compatProbeWire';
import { publishProviderModelInvalidation } from './providerModelInvalidationEvents';

export const PROVIDER_ACCOUNT_UPDATE = 'gormlin.provider.account.update.v1' as const;
export const PROVIDER_ACCOUNT_SIGNIN = 'gormlin.provider.account.signin.v1' as const;

export type ProviderAccountAction = 'disable' | 'enable' | 'remove' | 'replace_key' | 'probe';
export type ProviderAccountNotice =
  | 'conversation_default_cleared' | 'fallback_steps_removed'
  | 'source_converted_to_pasted_key' | 'stored_key_erased' | 'stored_key_not_erased'
  | 'codex_sign_in_erased' | 'codex_sign_in_not_erased' | 'codex_cli_sign_in_kept' | 'routes_left_disabled';

/** One route an Enable could not switch back on, and why. */
export interface ProviderAccountRouteNotice {
  readonly route_instance_id: string;
  readonly label: string;
  readonly cause: 'route_type_not_registered' | 'route_settings_missing' | string;
}

export interface ProviderAccountUpdateReply {
  readonly command_id: string;
  readonly account_id: string;
  readonly action: ProviderAccountAction;
  readonly receipt_id: string;
  readonly resulting_revision: number;
  readonly key_verified: boolean;
  readonly key_cause?: string;
  readonly model_count?: number;
  readonly notices: readonly string[];
  readonly route_notices: readonly ProviderAccountRouteNotice[];
  /** The Codex sign-in folder a Remove erased or kept. */
  readonly sign_in_location?: string;
  readonly topology: ProviderTopologyPayload;
  /** Set only for the probe action. */
  readonly probe?: CompatProbeReport;
}

export interface ProviderAccountSignInReply {
  readonly command_id: string;
  readonly account_id: string;
  readonly state: 'launched';
  readonly sign_in_location: string;
  readonly command_line: string;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const malformed = (): never => { throw new Error('The host returned an account change receipt Gormlin cannot read. Refresh to see the current state.'); };
const object = (value: unknown): Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : malformed();
const text = (value: unknown, max = 4096): string => typeof value === 'string' && value.length <= max ? value : malformed();
const count = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : malformed();

function parseUpdate(value: unknown, commandID: string, accountID: string): ProviderAccountUpdateReply {
  const x = object(value);
  if (x.schema_version !== PROVIDER_ACCOUNT_UPDATE || x.command_id !== commandID || x.account_id !== accountID) return malformed();
  const action = text(x.action, 32);
  if (action !== 'disable' && action !== 'enable' && action !== 'remove' && action !== 'replace_key' && action !== 'probe') return malformed();
  const notices = Array.isArray(x.notices) ? x.notices.map((item) => text(item, 64)) : [];
  const routeNotices = Array.isArray(x.route_notices) ? x.route_notices.map((item) => {
    const notice = object(item);
    return { route_instance_id: text(notice.route_instance_id, 256), label: text(notice.label, 256), cause: text(notice.cause, 64) };
  }) : [];
  return {
    command_id: commandID, account_id: accountID, action, receipt_id: text(x.receipt_id, 256), resulting_revision: count(x.resulting_revision),
    key_verified: x.key_verified === true, ...(typeof x.key_cause === 'string' ? { key_cause: text(x.key_cause, 128) } : {}),
    ...(typeof x.model_count === 'number' ? { model_count: count(x.model_count) } : {}),
    notices, route_notices: routeNotices,
    ...(typeof x.sign_in_location === 'string' && x.sign_in_location !== '' ? { sign_in_location: text(x.sign_in_location) } : {}),
    topology: parseProviderTopology(x.topology),
    ...(x.probe === undefined || x.probe === null ? {} : { probe: parseCompatProbe(x.probe) }),
  };
}

export function providerAccountRequests(request: Request) {
  return {
    /** One account Save. `secret` is only sent for replace_key. */
    async updateProviderAccount(input: { accountID: string; action: ProviderAccountAction; secret?: string; model?: string }): Promise<ProviderAccountUpdateReply> {
      const commandID = crypto.randomUUID();
      const payload: Record<string, unknown> = { command_id: commandID, account_id: input.accountID, action: input.action };
      if (input.action === 'replace_key') payload.secret = input.secret ?? '';
      if (input.action === 'probe') payload.model = input.model ?? '';
      const raw = await request('command', PROVIDER_ACCOUNT_UPDATE, payload, [PROVIDER_ACCOUNT_UPDATE], 130_000);
      const reply = parseUpdate(raw, commandID, input.accountID);
      const cause = input.action === 'remove' ? 'account_removed'
        : input.action === 'enable' ? 'account_enabled' : input.action === 'disable' ? 'account_disabled'
        : input.action === 'probe' ? 'compat_dialect_probed' as const : undefined;
      if (cause) publishProviderModelInvalidation({ cause, accountId: reply.account_id,
        configurationRevision: reply.resulting_revision });
      return reply;
    },
    /** Opens the vendor's own sign-in for this account where it reads its login. */
    async launchProviderAccountSignIn(accountID: string): Promise<ProviderAccountSignInReply> {
      const commandID = crypto.randomUUID();
      const x = object(await request('command', PROVIDER_ACCOUNT_SIGNIN, { command_id: commandID, account_id: accountID }, [PROVIDER_ACCOUNT_SIGNIN], 35_000));
      if (x.schema_version !== PROVIDER_ACCOUNT_SIGNIN || x.command_id !== commandID || x.account_id !== accountID || x.state !== 'launched') return malformed();
      return { command_id: commandID, account_id: accountID, state: 'launched', sign_in_location: text(x.sign_in_location), command_line: text(x.command_line) };
    },
  };
}
