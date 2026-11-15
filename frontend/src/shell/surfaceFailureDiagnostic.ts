import type { ErrorInfo } from 'react';
import { pageHostClient } from '../bridge/client';

/** No arbitrary Error message or React props cross this boundary. Keep known causes and code locations. */
export function surfaceFailureDiagnostic(error: unknown, info: ErrorInfo) {
  const message = error instanceof Error ? error.message : '';
  const name = error instanceof Error && /^(?:Error|TypeError|RangeError|ReferenceError|SyntaxError|URIError|EvalError)$/.test(error.name) ? error.name : 'UnknownError';
  const known = [
    [/Cannot read properties of (undefined|null)/, 'property access on missing value'],
    [/is not a function/, 'called value is not a function'],
    [/is not iterable/, 'value is not iterable'],
    [/Maximum call stack size exceeded/, 'maximum call stack exceeded'],
    [/Rendered (more|fewer) hooks/, 'React hook order changed'],
    [/Too many re-renders|Maximum update depth exceeded/, 'React render loop'],
    [/Objects are not valid as a React child/, 'invalid React child'],
    [/surface render diagnostic/, 'explicit surface render diagnostic'],
  ] as const;
  const reactCode = message.match(/^Minified React error #(\d{1,5});/);
  const cause = `${name}: ${reactCode ? `React error ${reactCode[1]}` : known.find(([pattern]) => pattern.test(message))?.[1] ?? 'unclassified render exception (message withheld)'}`;
  // Fingerprint correlates repeated unknown causes without retaining page/transcript text.
  let fingerprint = 2166136261;
  for (const char of message.slice(0, 4096)) fingerprint = Math.imul(fingerprint ^ char.charCodeAt(0), 16777619);
  const locations = `${error instanceof Error ? error.stack ?? '' : ''}\n${info.componentStack ?? ''}`
    .match(/[a-zA-Z0-9_.-]+\.(?:js|jsx|ts|tsx):\d{1,8}:\d{1,8}/g)?.slice(0, 4).join(', ') ?? 'code location unavailable';
  return { cause, source: locations.slice(0, 256), fingerprint: (fingerprint >>> 0).toString(16) };
}

export async function reportSurfaceFailure(surface: string, traceId: string, capturedAt: string, diagnostic: ReturnType<typeof surfaceFailureDiagnostic>): Promise<void> {
  await pageHostClient().uiEvent({ level: 'error', event: 'shell.surface_render_failed', surface: 'shell', operation_id: traceId,
    cause: diagnostic.cause, fields: { failed_surface: surface, captured_at: capturedAt, source: diagnostic.source, cause_fingerprint: diagnostic.fingerprint } });
}
