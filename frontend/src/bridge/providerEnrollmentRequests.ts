
const encoder = new TextEncoder();
export const enrollmentText = (v: unknown, limit = 256): v is string => typeof v === 'string' && v.length > 0 && v.trim() === v
  && encoder.encode(v).length <= limit && !/[\u0000-\u001f\u007f-\u009f]/u.test(v);

export function validNativeExecutable(value: unknown): value is string {
  return enrollmentText(value, 2048) && /^(?:[A-Za-z]:[\\/]|\\\\|\/)/.test(value) && !/[{}%$]/.test(value);
}

export function validEnrollmentSource(x: { readonly route_type_id?: unknown; readonly base_url?: unknown;
  readonly environment_name?: unknown; readonly local_only?: unknown; readonly execution_mode?: unknown; readonly native_executable?: unknown;
  readonly native_installation_path?: unknown }): boolean {
  if (!enrollmentText(x.base_url, 2048)) return false;
  if (x.native_executable !== undefined && x.native_executable !== ''
    && (x.route_type_id !== 'openai.subscription.app-server' || !validNativeExecutable(x.native_executable))) return false;
  if (x.native_installation_path !== undefined && x.native_installation_path !== ''
    && (x.route_type_id !== 'openai.subscription.app-server' || !validNativeExecutable(x.native_installation_path))) return false;
  // Do not retain a pasted key, auth URL, or a source other than the named policy.
  if (x.route_type_id === 'ollama.local.proxy' || x.route_type_id === 'ollama.subscription.local-relay') {
    const relay = x.route_type_id === 'ollama.subscription.local-relay';
    if (relay && x.local_only !== false) return false;
    if (!relay && x.local_only !== true) return false;
    if (x.environment_name !== '') return false;
    if (!/^http:\/\/(?:localhost|127\.0\.0\.1|\[::1\])(?::[0-9]+)?\/?$/i.test(x.base_url)) return false;
    try {
      const url = new URL(x.base_url);
      const host = url.hostname.toLowerCase();
      if (url.protocol !== 'http:' || !['localhost', '127.0.0.1', '[::1]', '::1'].includes(host)
        || url.username !== '' || url.password !== '' || (url.pathname !== '' && url.pathname !== '/')
        || url.search !== '' || url.hash !== '' || (url.port !== '' && (!/^\d+$/.test(url.port)
          || Number(url.port) < 1 || Number(url.port) > 65535))) return false;
    } catch { return false; }
  } else {
    // The Claude subscription route accepts either source policy: a blank name
    // keeps the Claude CLI credential file, and a valid name selects the
    // long-lived subscription token held in exactly that variable. Codex names
    // no variable at all; every other route here requires one.
    const named = typeof x.environment_name === 'string' && x.environment_name !== '';
    const validName = named && enrollmentText(x.environment_name) && /^[A-Za-z_][A-Za-z0-9_]*$/.test(x.environment_name as string);
    const noEnv = x.route_type_id === 'openai.subscription.app-server';
    const optionalEnv = x.route_type_id === 'anthropic.subscription.messages';
    if (x.local_only !== false || typeof x.environment_name !== 'string') return false;
    if (noEnv ? named : optionalEnv ? (named && !validName) : !validName) return false;
    if (noEnv && x.execution_mode !== 'native_agent') return false;
    const ordinaryOnly = ['anthropic.subscription.messages', 'anthropic.api.messages', 'openai.api.http'];
    if (ordinaryOnly.includes(String(x.route_type_id)) && x.execution_mode !== undefined && x.execution_mode !== 'ordinary') return false;
    const origin = x.route_type_id === 'gemini.api.generate-content' ? 'https://generativelanguage.googleapis.com'
      : x.route_type_id === 'ollama.subscription.cloud-http' ? 'https://ollama.com'
      : x.route_type_id === 'anthropic.subscription.messages' || x.route_type_id === 'anthropic.api.messages' ? 'https://api.anthropic.com'
      : x.route_type_id === 'openai.api.http' ? 'https://api.openai.com'
      : x.route_type_id === 'openai.subscription.app-server' ? 'https://api.openai.com/v1' : null;
    if (!origin || (x.base_url !== origin && x.base_url !== `${origin}/`)) return false;
  }
  return true;
}
