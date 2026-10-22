import type { HostDiagnosticsReply } from '../bridge/hostDiagnosticsWire';
import { CopyDiagnosticButton } from './CopyDiagnosticButton';
import { buildFields, buildIdentityText } from './diagnosticValues';
import { HostRuntimeDetails } from './HostRuntimeDetails';
export function BuildIdentityPanel({ reply, error }: { readonly reply: HostDiagnosticsReply | null; readonly error: string | null }) {
  const build = reply?.build;
  const problem = build?.error && typeof build.error === 'object' ? build.error as Record<string, unknown> : null;
  const unavailable = build?.unavailable;
  const hasUnavailable = unavailable !== undefined && unavailable !== null && typeof unavailable === 'object';
  return <section className="diagnostics__section" aria-labelledby="diagnostics-build-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-build-heading">Build and host</h2><span>Values reported by the running host.</span></div>
    {problem ? <p className="diagnostics__error">{String(problem.message ?? problem.code ?? 'Build identity unavailable.')}</p> : null}
    {error && !reply && <p role="status">Build identity unavailable while diagnostics are unreachable.</p>}
    <dl className="diagnostics__build">{buildFields.map(([label, key]) => <div key={key}><dt>{label}</dt><dd>{typeof build?.[key] === 'string' && build[key] ? String(build[key]) : '—'}</dd></div>)}</dl>
    {hasUnavailable && <ul className="diagnostics__unavailable">{Object.entries(unavailable as Record<string, unknown>).map(([key, value]) => <li key={key}>{key}: {String(value)}</li>)}</ul>}
    <HostRuntimeDetails reply={reply} />
    <CopyDiagnosticButton text={buildIdentityText(reply)} label="Copy all" description="Copy build, host, credential source and queue observations" />
  </section>;
}
