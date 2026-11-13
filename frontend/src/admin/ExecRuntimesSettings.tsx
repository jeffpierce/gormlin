import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView, ExecRuntimeObservation } from '../bridge/configClient';
import { adminErrorText } from './adminErrorText';
import './ExecRuntimesSettings.css';

const LABELS: Readonly<Record<string, string>> = {
  pwsh: 'PowerShell (pwsh)', cmd: 'Command Prompt (cmd)', bash: 'Bash (bash)', wsl: 'Windows Subsystem for Linux (wsl)',
};
// Off Windows the host's one script runtime keeps the id "bash" and runs POSIX sh.
const label = (id: string): string => id === 'bash' && !navigator.platform.startsWith('Win') ? 'POSIX shell (sh)' : LABELS[id] ?? id;

/** The runtimes this host's operating system has, as the host reports them. */
const runtimeIds = (config: ConfigView | null): string[] => config?.exec_runtime_state?.runtimes.map((item) => item.runtime_id) ?? [];

type Drafts = Record<string, string>;
const draftsFrom = (config: ConfigView): Drafts => Object.fromEntries(
  runtimeIds(config).map((id) => [id, config.exec_runtimes[id] ?? '']),
);

export function ExecRuntimesSettings({ client }: { readonly client: HostClient }) {
  const [config, setConfig] = useState<ConfigView | null>(null);
  const [drafts, setDrafts] = useState<Drafts>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const readback = async (resetDrafts: boolean) => {
    setBusy(true);
    try {
      const next = await client.readConfig();
      setConfig(next);
      if (resetDrafts) setDrafts(draftsFrom(next));
      setError(null);
      return next;
    } catch (cause) {
      setError(adminErrorText(cause, 'Runtime configuration readback failed.'));
      return null;
    } finally { setBusy(false); }
  };

  useEffect(() => { void readback(true); }, [client]);

  const save = async () => {
    if (!config || busy) return;
    setBusy(true); setError(null); setStatus(null);
    // A saved value for a runtime this system does not have is kept as it is.
    const shown = new Set<string>(runtimeIds(config));
    const overrides: Record<string, string> = Object.fromEntries(
      Object.entries(config.exec_runtimes).filter(([id]) => !shown.has(id)),
    );
    for (const id of shown) {
      const value = drafts[id]?.trim() ?? '';
      if (value) overrides[id] = value;
    }
    try {
      const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { exec_runtimes: overrides } });
      if (receipt.outcome !== 'applied') {
        setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`);
        return;
      }
      const observed = await client.readConfig();
      setConfig(observed);
      setDrafts(draftsFrom(observed));
      setStatus(`Saved and read back configuration revision ${observed.revision}.`);
    } catch (cause) {
      setError(adminErrorText(cause, 'Runtime overrides could not be saved and read back.'));
    } finally { setBusy(false); }
  };

  const observations = new Map<string, ExecRuntimeObservation>(
    config?.exec_runtime_state?.runtimes.map((item) => [item.runtime_id, item]) ?? [],
  );
  return <div className="adminRuntime__card execRuntimes" aria-labelledby="exec-runtimes-heading">
    <h2 id="exec-runtimes-heading">Command runtimes</h2>
    <p className="adminRuntime__help" title="Set an executable override for each named runtime. Leave a field blank to use host discovery for that runtime. Changes apply to newly accepted work.">Blank uses host discovery. Applies to new work.</p>
    {config && runtimeIds(config).length === 0 && <p className="adminRuntime__notice">The host did not report its command runtimes.</p>}
    {runtimeIds(config).map((id) => {
      const observed = observations.get(id);
      return <fieldset className="execRuntimes__runtime" key={id}>
        <legend>{label(id)}</legend>
        <label className="adminRuntime__field" htmlFor={`exec-runtime-${id}`}>Executable override
          <input id={`exec-runtime-${id}`} value={drafts[id] ?? ''} onChange={(event) => setDrafts({ ...drafts, [id]: event.target.value })} disabled={busy} placeholder="Host discovery" />
        </label>
        <dl><dt>Saved desired value</dt><dd><code>{config?.exec_runtimes[id] || 'Host discovery'}</code></dd>
          <dt>Observed state</dt><dd>{observed?.state ?? 'Observation unavailable'}</dd>
          <dt>Observed executable</dt><dd><code>{observed?.executable || 'No executable path observed'}</code></dd>
          <dt>Discovery source</dt><dd>{observed?.source ?? 'Source unavailable'}</dd>
          {observed?.cause && <><dt>Unresolved cause</dt><dd className="adminRuntime__cause">{observed.cause}</dd></>}
        </dl>
      </fieldset>;
    })}
    <div className="execRuntimes__actions">
      <button type="button" onClick={() => void readback(true)} disabled={busy}>{busy ? 'Working…' : 'Refresh runtime state'}</button>
      <button type="button" onClick={() => void save()} disabled={busy || runtimeIds(config).length === 0}>Save runtime settings</button>
    </div>
    {config?.exec_runtime_state && <p className="adminRuntime__help">Observed at {config.exec_runtime_state.observed_at} · configuration revision {config.exec_runtime_state.config_revision}</p>}
    {error && <p role="alert" className="adminRuntime__cause"><CodedMessage text={error} /></p>}
    {status && <p role="status" className="adminRuntime__status">{status}</p>}
  </div>;
}
