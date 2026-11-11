import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import { adminErrorText } from './adminErrorText';
import './SkillsDirectorySettings.css';

export function SkillsDirectorySettings({ client }: { readonly client: HostClient }) {
  const [config, setConfig] = useState<ConfigView | null>(null);
  const [directoriesText, setDirectoriesText] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const read = async () => {
    const next = await client.readConfig();
    setConfig(next);
    setDirectoriesText(next.skills_directories.join('\n'));
  };

  useEffect(() => {
    let live = true;
    client.readConfig().then((next) => {
      if (live) { setConfig(next); setDirectoriesText(next.skills_directories.join('\n')); setError(null); }
    }).catch((cause) => {
      if (live) setError(adminErrorText(cause, 'Skills directory settings could not be read.'));
    });
    return () => { live = false; };
  }, [client]);

  const directories = directoriesText.split(/\r?\n/).filter((value) => value.trim() !== '');
  const dirty = config !== null && JSON.stringify(directories) !== JSON.stringify(config.skills_directories);
  const save = async () => {
    if (!config) return;
    setBusy(true); setError(null); setStatus(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { skills_directories: directories } });
      if (receipt.outcome !== 'applied' || receipt.resulting_revision === null) {
        setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`);
        return;
      }
      const savedRevision = receipt.resulting_revision;
      setStatus(`Directories saved at configuration revision ${savedRevision}.`);
      try { await read(); }
      catch (cause) {
        setError(`Saved at configuration revision ${savedRevision}, but readback failed: ${adminErrorText(cause, 'the saved directories could not be read.')}`);
      }
    } catch (cause) {
      setError(adminErrorText(cause, 'Skills directory settings could not be saved.'));
    } finally { setBusy(false); }
  };

  const discard = () => {
    if (config) setDirectoriesText(config.skills_directories.join('\n'));
    setError(null); setStatus(null);
  };

  return <section className="skillsDirectorySettings" aria-labelledby="skills-directory-heading">
    <h2 id="skills-directory-heading">Skills directories</h2>
    <p className="skillsDirectorySettings__note" title="New messages read skills from these directories. The skill tool lists available skills and loads their instructions. Later directories override same-name skills from earlier directories.">New messages read skills from these directories.</p>
    <label htmlFor="skills-directory-paths">One directory path per line</label>
    <textarea id="skills-directory-paths" value={directoriesText} onChange={(event) => { setDirectoriesText(event.target.value); setStatus(null); }} disabled={busy} rows={5} spellCheck={false} />
    <p className="skillsDirectorySettings__help" title="Leave the list empty to disable skill directories. By default, Gormlin uses the profile’s skills folder.">Empty turns them off. Default: profile skills folder.</p>
    <footer><span>{dirty ? 'Unsaved changes' : `Configuration revision ${config?.revision ?? 'not read yet'}`}</span>
      <button type="button" onClick={discard} disabled={busy || !dirty}>Discard</button>
      <button type="button" onClick={() => void save()} disabled={busy || !dirty}>{busy ? 'Saving…' : 'Save directories'}</button>
    </footer>
    {error && <p role="alert" className="skillsDirectorySettings__error"><CodedMessage text={error} /></p>}
    {status && <p role="status" className="skillsDirectorySettings__status">{status}</p>}
  </section>;
}
