import { codexInstallActive } from '../bridge/codexInstallClient';
import { stateFor } from '../state-vocab';
import { OnboardingStateRow } from './OnboardingStateRow';
import type { CodexInstallController } from './useCodexInstall';

/** The same consent and exact operation controls appear in Admin and setup. */
export function CodexInstallPanel({ installer }: { readonly installer: CodexInstallController }) {
  const row = installer.observation;
  const active = row && codexInstallActive(row.state);
  const found = row?.codex_found === true;
  return <section className="setup__consent" aria-label="Install Codex">
    <h3>Install Codex</h3>
    <p>The official installer downloads Codex into your user directories and updates your user PATH.
      On macOS and Linux it may also update a shell startup file. Administrator permission is not expected.</p>
    {row && <OnboardingStateRow state={stateFor(active ? 'loading' : row.state === 'failed' ? 'failed' : found ? 'healthy' : 'pending')}
      line={active ? row.state === 'cancelling' ? 'Cancelling Codex install' : 'Installing Codex' : found ? 'Codex found' : `Codex install: ${row.state}`}
      cause={row.cause_type ?? row.discovery_cause} />}
    {row?.exit_code !== undefined && <p>Installer exit code: {row.exit_code}</p>}
    {row?.process_error && <p role="alert">Process cause: {row.process_error}</p>}
    {row?.termination_error && <p role="alert">Cancellation cause: {row.termination_error}</p>}
    {installer.error && <OnboardingStateRow state={stateFor('unavailable')} line={installer.error} live="alert" retry={{ run: () => void installer.read(), label: 'Check again' }} />}
    {found && <p>Start Codex and sign in using the exact external Codex home you want this account to use. Then check the provider again.</p>}
    <div className="setup__actions">
      {row?.codex_found === false && !active && <button type="button" className="setup__primary" disabled={installer.busy || !row || Boolean(installer.error)}
        onClick={() => void installer.install()}>Run the Codex install</button>}
      {active && <button type="button" disabled={installer.busy || row.state === 'cancelling'} onClick={() => void installer.cancel()}>Cancel install</button>}
      <button type="button" onClick={installer.close}>Close</button>
    </div>
  </section>;
}
