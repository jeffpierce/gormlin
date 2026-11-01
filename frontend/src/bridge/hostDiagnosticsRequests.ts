import { Schema } from './schemaNames';
import type { HostDiagnosticsReply, HostDiagnosticsRequest, DiagnosticEntry, DiagnosticSectionName, DiagnosticSectionError } from './hostDiagnosticsWire';
import type { PalaceAccessLevel, PalaceFaceState, PalaceFaceAccess } from './requestPolicyWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Row = Record<string, unknown>;
const object = (value: unknown, label: string): Row => {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Row;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed ${label}.`);
  return value as number;
};
const entry = (value: unknown, index: number): DiagnosticEntry => {
  const row = object(value, `diagnostics.entries[${index}]`);
  if (row.previous_session !== true && row.previous_session !== false) throw new Error('Malformed diagnostics.previous_session.');
  const attrs = object(row.attrs ?? {}, `diagnostics.entries[${index}].attrs`);
  const stringAttrs: Record<string, string> = {};
  for (const [key, item] of Object.entries(attrs)) stringAttrs[key] = text(item, `diagnostics.attrs.${key}`);
  return {
    ...(row.seq === undefined ? {} : { seq: integer(row.seq, 'diagnostics.seq') }),
    time: text(row.time, 'diagnostics.time'), level: text(row.level, 'diagnostics.level'),
    module: text(row.module, 'diagnostics.module'), message: text(row.message, 'diagnostics.message'), attrs: stringAttrs,
    previous_session: row.previous_session,
    ...(typeof row.operation_id === 'string' ? { operation_id: row.operation_id } : {}),
    ...(typeof row.trace_id === 'string' ? { trace_id: row.trace_id } : {}),
    ...(typeof row.error_type === 'string' ? { error_type: row.error_type } : {}),
    ...(typeof row.cause === 'string' ? { cause: row.cause } : {}),
  };
};
const sections: readonly DiagnosticSectionName[] = ['session', 'build', 'metrics', 'components', 'host_tasks', 'tool_faces', 'storage', 'config_file'];
const parseCause = (value: unknown): DiagnosticSectionError['underlying_cause'] => {
  if (value === undefined || value === null) return undefined;
  const row = object(value, 'diagnostic underlying cause');
  return { source: text(row.source, 'diagnostic cause source'), type: text(row.type, 'diagnostic cause type'), message: text(row.message, 'diagnostic cause message') };
};
const faceState = (value: unknown, index: number): PalaceFaceState => {
  const row = object(value, `diagnostics.tool_faces.faces[${index}]`);
  if (typeof row.configured !== 'boolean' || typeof row.serving !== 'boolean' || typeof row.hook_enabled !== 'boolean' || !Array.isArray(row.families)) throw new Error(`Malformed diagnostics.tool_faces.faces[${index}].`);
  const accessRow = row.access === undefined || row.access === null ? {} : object(row.access, `diagnostics.tool_faces.faces[${index}].access`);
  const level = (value: unknown, label: string): PalaceAccessLevel => {
    if (value === 'none' || value === 'read' || value === 'write') return value;
    throw new Error(`Malformed ${label}; expected none, read or write.`);
  };
  const dbs = accessRow.databases === undefined ? {} : object(accessRow.databases, `diagnostics.tool_faces.faces[${index}].access.databases`);
  const access: PalaceFaceAccess = { ...(accessRow.default === undefined || accessRow.default === '' ? {} : { default: level(accessRow.default, 'diagnostic access default') }),
    databases: Object.fromEntries(Object.entries(dbs).map(([name, item]) => [name, level(item, `diagnostic access ${name}`)])) };
  return { configured: row.configured, serving: row.serving, ...(typeof row.id === 'string' ? { id: row.id } : {}),
    label: text(row.label, `tool_faces.faces[${index}].label`), listen: text(row.listen, `tool_faces.faces[${index}].listen`),
    ...(typeof row.address === 'string' ? { address: row.address } : {}), ...(typeof row.previous_address === 'string' ? { previous_address: row.previous_address } : {}),
    families: row.families.map((item, familyIndex) => text(item, `tool_faces.faces[${index}].families[${familyIndex}]`)),
    ...(Array.isArray(row.unavailable) ? { unavailable: row.unavailable.map((item, familyIndex) => text(item, `tool_faces.faces[${index}].unavailable[${familyIndex}]`)) } : {}),
    hook_enabled: row.hook_enabled, ...(typeof row.role === 'string' && row.role !== '' ? { role: row.role } : {}), ...(row.allow_remote === true ? { allow_remote: true } : {}), access, config_revision: integer(row.config_revision, `tool_faces.faces[${index}].config_revision`),
    ...(typeof row.cause === 'string' ? { cause: row.cause } : {}), ...(typeof row.source === 'string' ? { source: row.source } : {}) };
};
const diagnosticError = (row: Row): DiagnosticSectionError => ({ code: text(row.code, 'diagnostic error code'), message: text(row.message, 'diagnostic error message'),
  ...(row.underlying_cause == null ? {} : { underlying_cause: parseCause(row.underlying_cause) }) });
const parseReply = (value: unknown): HostDiagnosticsReply => {
  const row = object(value, 'host diagnostics'); const recent = object(row.recent, 'host diagnostics.recent');
  if (!Array.isArray(recent.entries)) throw new Error('Malformed host diagnostics entries.');
  const parsed: Record<string, unknown> = {};
  for (const name of sections) {
    const section = row[name];
    if (section !== undefined) {
      const parsedSection = object(section, `host diagnostics.${name}`);
      if (name === 'tool_faces') {
        if (parsedSection.error !== undefined) parsed[name] = diagnosticError(object(parsedSection.error, 'host diagnostics.tool_faces.error'));
        else if (parsedSection.code !== undefined) parsed[name] = diagnosticError(parsedSection);
        else {
          if (typeof parsedSection.composed !== 'boolean' || !Array.isArray(parsedSection.faces)) throw new Error('Malformed host diagnostics.tool_faces.');
          parsed[name] = { composed: parsedSection.composed, faces: parsedSection.faces.map(faceState) };
        }
        continue;
      }
      if (parsedSection.error !== undefined) {
        const error = object(parsedSection.error, `host diagnostics.${name}.error`);
        parsed[name] = { error: { code: text(error.code, 'diagnostic error code'), message: text(error.message, 'diagnostic error message'), ...(error.underlying_cause == null ? {} : { underlying_cause: parseCause(error.underlying_cause) }) } };
      } else parsed[name] = parsedSection;
    }
  }
  return {
    captured_at: text(row.captured_at, 'host diagnostics.captured_at'), session_id: text(row.session_id, 'host diagnostics.session_id'),
    recent: { entries: recent.entries.map(entry), newest_seq: integer(recent.newest_seq, 'diagnostics.newest_seq'),
      newest_error_seq: integer(recent.newest_error_seq, 'diagnostics.newest_error_seq'), errors_after: integer(recent.errors_after, 'diagnostics.errors_after'), warnings_after: integer(recent.warnings_after, 'diagnostics.warnings_after'),
      rolled_off: integer(recent.rolled_off, 'diagnostics.rolled_off'), capacity: integer(recent.capacity, 'diagnostics.capacity'), log_path: text(recent.log_path, 'diagnostics.log_path'),
      logging: (() => { const logging = object(recent.logging, 'diagnostics.logging'); return { desired_format: text(logging.desired_format, 'diagnostics.logging.desired_format'), desired_path: text(logging.desired_path, 'diagnostics.logging.desired_path'), desired_retention_budget_bytes: integer(logging.desired_retention_budget_bytes, 'diagnostics.logging.desired_retention_budget_bytes'), observed_format: text(logging.observed_format, 'diagnostics.logging.observed_format'), observed_path: text(logging.observed_path, 'diagnostics.logging.observed_path'), observed_retention_budget_bytes: integer(logging.observed_retention_budget_bytes, 'diagnostics.logging.observed_retention_budget_bytes'), retained_compressed_bytes: integer(logging.retained_compressed_bytes, 'diagnostics.logging.retained_compressed_bytes'), retention_keeping_seconds: integer(logging.retention_keeping_seconds, 'diagnostics.logging.retention_keeping_seconds'), ...(typeof logging.retention_error === 'string' ? { retention_error: logging.retention_error } : {}), ...(typeof logging.runtime_error === 'string' ? { runtime_error: logging.runtime_error } : {}), ...(typeof logging.consumer_error === 'string' ? { consumer_error: logging.consumer_error } : {}), configuration_revision: integer(logging.configuration_revision, 'diagnostics.logging.configuration_revision') }; })() },
    ...parsed,
  } as HostDiagnosticsReply;
};
export function hostDiagnosticsRequests(request: Request) {
  return { async hostDiagnostics(options: HostDiagnosticsRequest = {}): Promise<HostDiagnosticsReply> {
    for (const name of options.sections ?? []) if (!sections.includes(name)) throw new Error(`Unknown diagnostics section: ${name}`);
    for (const [key, value] of Object.entries({ after_seq: options.after_seq, limit: options.limit, count_errors_after_seq: options.count_errors_after_seq })) {
      if (value !== undefined && (!Number.isSafeInteger(value) || value < 0)) throw new Error(`Invalid diagnostics ${key}.`);
    }
    const payload = { ...(options.sections ? { sections: options.sections } : {}), ...(options.after_seq === undefined ? {} : { after_seq: options.after_seq }),
      ...(options.limit === undefined ? {} : { limit: options.limit }), ...(options.count_errors_after_seq === undefined ? {} : { count_errors_after_seq: options.count_errors_after_seq }) };
    return parseReply(await request('query', Schema.HostDiagnostics, payload, [Schema.HostDiagnostics], 30_000));
  } };
}
