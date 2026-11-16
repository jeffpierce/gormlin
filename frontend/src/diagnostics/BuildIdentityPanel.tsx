import type { HostDiagnosticsReply } from '../bridge/generated/hostDiagnostics.gen';
import { CopyDiagnosticButton } from './CopyDiagnosticButton';
import { buildFields, buildIdentityText, buildValue } from './diagnosticValues';
import { HostRuntimeDetails } from './HostRuntimeDetails';
export function BuildIdentityPanel({ reply, error }: { readonly reply: HostDiagnosticsReply | null; readonly error: string | null }) {
  const build = reply?.build;
  const problem = reply?.section_errors?.build;
  const unavailable = build?.unavailable;
  return <section className="diagnostics__section" aria-labelledby="diagnostics-build-heading">
    <div className="diagnostics__sectionHead"><h2 id="diagnostics-build-heading">Build and host</h2><span>Values reported by the running host.</span></div>
    {problem ? <p className="diagnostics__error">{problem.message || problem.code || 'Build identity unavailable.'}</p> : null}
    {error && !reply && <p role="status">Build identity unavailable while diagnostics are unreachable.</p>}
    <dl className="diagnostics__build">{buildFields.map(([label, key]) => <div key={key}><dt>{label}</dt><dd>{buildValue(key, build?.[key]) || 'not reported'}</dd></div>)}</dl>
    {unavailable && Object.keys(unavailable).length > 0 && <ul className="diagnostics__unavailable">{Object.entries(unavailable).map(([key, value]) => <li key={key}>{key}: {value}</li>)}</ul>}
    <HostRuntimeDetails reply={reply} />
    <CopyDiagnosticButton text={buildIdentityText(reply)} label="Copy all" description="Copy build, host, credential source and queue observations" />
  </section>;
}
