import { Schema } from './schemaNames';
import { codexInstallActive, type CodexInstallClient, type CodexInstallObservation } from './codexInstallWire';
import type { ClientRequest } from './clientRequests';

const invalid = (): never => { throw Object.assign(new Error('The host returned an incomplete Codex install observation.'), { code: 'codex_install_reply_invalid' }); };
const text = (value: unknown, max = 2048): string => typeof value === 'string' && value.length <= max && !/[\u0000-\u001f]/.test(value) ? value : invalid();
const optionalText = (value: unknown, max?: number): string | undefined => value === undefined ? undefined : text(value, max);
const date = (value: unknown): string => { const result = text(value, 64); return Number.isFinite(Date.parse(result)) ? result : invalid(); };
const integer = (value: unknown): number | undefined => value === undefined ? undefined : Number.isSafeInteger(value) ? value as number : invalid();
const cause = (value: unknown): string | undefined => {
  if (value === undefined) return undefined;
  const result = text(value, 96); return /^[a-zA-Z0-9_-]+$/.test(result) ? result : invalid();
};
export function parseCodexInstall(value: unknown): CodexInstallObservation {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return invalid();
  const row = value as Record<string, unknown>;
  if (row.schema_version !== Schema.CodexInstall || !['idle', 'starting', 'running', 'cancelling', 'done', 'failed', 'cancelled', 'already_present'].includes(String(row.state))) return invalid();
  const state = row.state as CodexInstallObservation['state'];
  const command_id = optionalText(row.command_id, 128);
  if (codexInstallActive(state) && !command_id || row.codex_found !== undefined && typeof row.codex_found !== 'boolean') return invalid();
  const duration_ms = integer(row.duration_ms); if (duration_ms !== undefined && duration_ms < 0) return invalid();
  return { schema_version: Schema.CodexInstall, state, command_id, observed_at: date(row.observed_at),
    started_at: row.started_at === undefined ? undefined : date(row.started_at), exit_code: integer(row.exit_code), duration_ms,
    termination_error: optionalText(row.termination_error, 256), process_error: optionalText(row.process_error, 256),
    cause_type: cause(row.cause_type), codex_found: row.codex_found as boolean | undefined,
    codex_path: optionalText(row.codex_path, 4096), discovery_cause: cause(row.discovery_cause) };
}
export function codexInstallRequests(request: ClientRequest): CodexInstallClient {
  return {
    async readCodexInstall() { return parseCodexInstall(await request('query', Schema.CodexInstall, { action: 'read' }, [Schema.CodexInstall], 30_000)); },
    async installCodex() { return parseCodexInstall(await request('command', Schema.CodexInstall, { action: 'install' }, [Schema.CodexInstall], 30_000)); },
    async cancelCodexInstall(command_id) {
      if (!command_id || command_id.length > 128) return invalid();
      const result = parseCodexInstall(await request('command', Schema.CodexInstall, { action: 'cancel', command_id }, [Schema.CodexInstall], 30_000));
      if (result.command_id !== command_id) return invalid();
      return result;
    },
  };
}
