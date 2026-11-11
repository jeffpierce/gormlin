import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PalaceProfile } from '../bridge/configClient';
import { adminErrorText } from './adminErrorText';
import './PalaceProfilesSettings.css';

const roleNames = ['personal', 'shared', 'about', 'project', 'sessions', 'handoff'] as const;
type RoleName = typeof roleNames[number];
interface ProfileDraft extends Omit<PalaceProfile, 'databases' | 'roles'> {
  readonly draftKey: string; readonly databasesText: string; readonly rolesDefined: boolean; readonly roleDraft: Record<RoleName, string>;
}
const roleToken = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;
const draftsFrom = (profiles: readonly PalaceProfile[]): ProfileDraft[] => profiles.map((profile) => ({
  name: profile.name, standing: profile.standing, draftKey: crypto.randomUUID(), databasesText: profile.databases.join('\n'),
  rolesDefined: profile.roles !== undefined,
  roleDraft: Object.fromEntries(roleNames.map((role) => [role, profile.roles?.[role] ?? ''])) as Record<RoleName, string>,
}));
const cloneDrafts = (profiles: readonly ProfileDraft[]) => profiles.map((profile) => ({ ...profile, roleDraft: { ...profile.roleDraft } }));
function profilesForSave(drafts: readonly ProfileDraft[]): PalaceProfile[] {
  if (drafts.length > 64) throw new Error('Palace profiles can contain at most 64 entries.');
  return drafts.map((profile, index) => {
    const databases = profile.databasesText === '' ? [] : profile.databasesText.split(/\r?\n/);
    if (databases[databases.length - 1] === '' && /\r?\n$/.test(profile.databasesText)) databases.pop();
    if (databases.length > 16) throw new Error(`Profile ${profile.name || index + 1}: at most 16 databases are allowed.`);
    const seen = new Set<string>();
    for (const name of databases) {
      if (name.trim() === '' || name.trim() !== name) throw new Error(`Profile ${profile.name || index + 1}: database names must be nonblank and have no leading or trailing spaces.`);
      if (seen.has(name)) throw new Error(`Profile ${profile.name || index + 1}: database ${JSON.stringify(name)} is listed twice.`);
      seen.add(name);
    }
    if (!profile.rolesDefined) return { name: profile.name, databases, standing: profile.standing };
    for (const role of roleNames) {
      const database = profile.roleDraft[role];
      if (database !== '' && !roleToken.test(database)) throw new Error(`Profile ${profile.name || index + 1}: ${role} must be a whole database token of letters, digits, underscore or hyphen (maximum 64 characters).`);
    }
    return { name: profile.name, databases, standing: profile.standing, roles: { ...profile.roleDraft } };
  });
}
const blankProfile = (): ProfileDraft => ({ name: '', standing: false, draftKey: crypto.randomUUID(), databasesText: '', rolesDefined: true,
  roleDraft: { personal: '', shared: '', about: '', project: '', sessions: '', handoff: '' } });

function ProfileEditor({ profile, onChange, onRemove, disabled }: { readonly profile: ProfileDraft; readonly onChange: (next: ProfileDraft) => void; readonly onRemove: () => void; readonly disabled: boolean }) {
  const set = (patch: Partial<ProfileDraft>) => onChange({ ...profile, ...patch });
  return <article className="palaceProfiles__profile">
    <header><h3>{profile.name || 'New profile'}</h3><button type="button" disabled={disabled} onClick={onRemove}>Remove profile</button></header>
    <div className="palaceProfiles__fields">
      <label>Profile name<input disabled={disabled} value={profile.name} onChange={(event) => set({ name: event.target.value })} /></label>
      <label className="palaceProfiles__check"><input disabled={disabled} type="checkbox" checked={profile.standing} onChange={(event) => set({ standing: event.target.checked })} />Standing profile</label>
      <label className="palaceProfiles__wide">Databases covered by this profile, one exact name per line<textarea disabled={disabled} rows={3} value={profile.databasesText} onChange={(event) => set({ databasesText: event.target.value })} spellCheck={false} /></label>
    </div>
    <label className="palaceProfiles__check"><input disabled={disabled} type="checkbox" checked={profile.rolesDefined} onChange={(event) => set({ rolesDefined: event.target.checked })} />Configure six-role bootstrap routing</label>
    {profile.rolesDefined ? <div className="palaceProfiles__roles">{roleNames.map((role) => <label key={role}>{role}<input disabled={disabled} value={profile.roleDraft[role]} onChange={(event) => set({ roleDraft: { ...profile.roleDraft, [role]: event.target.value } })} placeholder="Whole database name, or blank" /></label>)}</div>
      : <p className="palaceProfiles__help" title="Roles are omitted. Bootstrap keeps its explicit unresolved role-routing refusal for this profile.">Roles are off. Bootstrap refuses to route this profile.</p>}
    <p className="palaceProfiles__help" title="Role names are stored literally. Blank roles stay unassigned; no database names are derived from the profile name or from another role. At least one role must be set for bootstrap to route this profile.">Blank roles stay unassigned. Set at least one to route.</p>
  </article>;
}

export function PalaceProfilesSettings({ client }: { readonly client: HostClient }) {
  const [revision, setRevision] = useState(0); const [saved, setSaved] = useState<ProfileDraft[]>([]); const [draft, setDraft] = useState<ProfileDraft[]>([]);
  const [busy, setBusy] = useState(false); const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const mounted = useRef(false); const readSequence = useRef(0);
  const dirty = JSON.stringify(saved) !== JSON.stringify(draft);
  const hasDraft = useRef(dirty); hasDraft.current = dirty;
  const read = async (preserveDraft: boolean, announce = true, savedRevision?: number) => {
    const sequence = ++readSequence.current;
    setRefreshing(true); setError(null);
    try {
      const view = await client.readConfig();
      if (!mounted.current || sequence !== readSequence.current) return;
      if (preserveDraft && hasDraft.current) {
        setStatus(`Unsaved edits kept at base revision ${revision}. Current saved configuration is revision ${view.revision}; discard edits to load it.`);
        return;
      }
      const rows = draftsFrom(view.palace_profiles);
      setRevision(view.revision); setSaved(rows); setDraft(cloneDrafts(rows));
      if (announce) setStatus(`Loaded saved Palace profiles at revision ${view.revision}.`);
    } catch (cause) {
      if (mounted.current && sequence === readSequence.current) {
        const detail = adminErrorText(cause, 'configuration readback failed.');
        setError(savedRevision === undefined ? detail : `Saved at revision ${savedRevision}, but readback failed: ${detail}`);
      }
    } finally {
      if (mounted.current && sequence === readSequence.current) setRefreshing(false);
    }
  };
  useEffect(() => {
    mounted.current = true;
    void read(false);
    return () => { mounted.current = false; readSequence.current++; };
  }, [client]);
  const save = async () => {
    setBusy(true); setError(null); setStatus(null);
    try {
      const profiles = profilesForSave(draft);
      const receipt = await client.applyConfig({ expected_revision: revision, patch: { palace_profiles: profiles } });
      if (receipt.outcome !== 'applied' || receipt.resulting_revision === null) { setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      if (!mounted.current) return;
      const messages = [`Palace profiles saved at revision ${receipt.resulting_revision}.`];
      if (receipt.consumer_errors.length) messages.push(`Consumer reported: ${receipt.consumer_errors.join(' · ')}`);
      await read(false, false, receipt.resulting_revision);
      if (mounted.current) setStatus(messages.join(' '));
    } catch (cause) { setError(adminErrorText(cause, 'Palace profiles could not be saved.')); }
    finally { if (mounted.current) setBusy(false); }
  };
  const locked = busy || refreshing;
  return <section className="palaceProfiles" aria-labelledby="palace-profiles-heading">
    <header><h2 id="palace-profiles-heading">Palace bootstrap profiles</h2><p title="Configure literal database names for the six bootstrap roles.">Map each bootstrap role to an exact database name.</p></header>
    <div className="palaceProfiles__list">{draft.map((profile) => <ProfileEditor key={profile.draftKey} profile={profile} disabled={locked} onChange={(next) => setDraft((items) => items.map((item) => item.draftKey === profile.draftKey ? next : item))} onRemove={() => setDraft((items) => items.filter((item) => item.draftKey !== profile.draftKey))} />)}</div>
    <div className="palaceProfiles__actions"><span>{dirty ? `Unsaved changes · based on revision ${revision}` : `Saved configuration revision ${revision}`}</span><button type="button" disabled={locked} onClick={() => void read(true)}>{refreshing ? 'Reloading…' : 'Reload saved settings'}</button><button type="button" disabled={locked} onClick={() => setDraft((items) => [...items, blankProfile()])}>Add profile</button><button type="button" disabled={locked || !dirty} onClick={() => { setDraft(cloneDrafts(saved)); setError(null); setStatus(null); }}>Discard</button><button className="palaceProfiles__primary" type="button" disabled={locked || !dirty} onClick={() => void save()}>{busy ? 'Saving…' : 'Save profiles'}</button></div>
    {error && <p className="palaceProfiles__error" role="alert"><CodedMessage text={error} /></p>}{status && <p role="status">{status}</p>}
  </section>;
}
