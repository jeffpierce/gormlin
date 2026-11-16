import type { HostDiagnosticsReply } from '../bridge/generated/hostDiagnostics.gen';

export const buildFields = [
  ['Version', 'version'], ['Commit', 'commit'], ['Build time', 'build_time'], ['Go', 'go_version'],
  ['CEF build', 'cef_build'], ['Chromium', 'chromium_version'], ['Operating system', 'os'], ['Architecture', 'arch'],
  ['OS version', 'os_version'], ['Executable', 'executable'], ['CEF directory', 'cef_dir'],
  ['Data root', 'data_root'], ['Data root source', 'data_root_source'], ['Logs', 'log_dir'],
] as const;

// Launch sources the host reports for the data root, written as words; any other value is shown as observed.
const dataRootSourceWords = new Map<string, string>([
  ['flag', 'Set by --data-root at launch'],
  ['default-profile-selector', 'Chosen by the saved default profile'],
  ['default', 'Default location'],
]);

/** The text shown for one build field. */
export function buildValue(key: string, value: string | undefined): string | undefined {
  if (key === 'data_root_source' && value !== undefined) return dataRootSourceWords.get(value) ?? value;
  return value;
}

export function record(value: unknown): Readonly<Record<string, unknown>> | null {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Readonly<Record<string, unknown>> : null;
}

export function observedText(value: unknown): string {
  if (value === undefined || value === null || value === '') return 'not reported';
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') return String(value);
  if (Array.isArray(value) && value.length === 0) return 'None reported';
  return JSON.stringify(value, null, 2);
}

export function runtimeRows(reply: HostDiagnosticsReply | null): readonly (readonly [string, unknown])[] {
  const components = reply?.components;
  const metrics = reply?.metrics;
  // These are host-owned metadata projections, never job argv or transcript bodies.
  return [
    ['Configuration revision', components?.configuration_revision], ['Startup', components?.startup],
    ['Login environment', components?.login_environment], ['Provider runtime', components?.providers],
    ['Codex', components?.codex], ['Credential source observation', components?.credential_sources_error],
    ['Credential resolver outcomes', components?.credential_resolvers], ['Credential resolver observation error', components?.credential_resolvers_error],
    ['Runtime observation error', reply?.section_errors?.components], ['Bridge queues', metrics?.bridge_queues],
    ['Startup queue depth', metrics?.startup_queue_depth], ['Message queues', metrics?.message_queues],
    ['Last operation', metrics?.last_operation], ['Queue observation error', reply?.section_errors?.metrics],
  ];
}

export function buildIdentityText(reply: HostDiagnosticsReply | null): string {
  const rows: readonly (readonly [string, unknown])[] = [
    ...buildFields.map(([label, key]) => [label, buildValue(key, reply?.build?.[key])] as const),
    ['Unavailable build values', reply?.build?.unavailable], ['Build observation error', reply?.section_errors?.build],
    ['Captured at', reply?.captured_at], ['Session', reply?.session_id], ...runtimeRows(reply),
    ['Credential sources found', reply?.components?.credential_sources],
  ];
  return rows.map(([label, value]) => `${label}: ${observedText(value)}`).join('\n');
}
