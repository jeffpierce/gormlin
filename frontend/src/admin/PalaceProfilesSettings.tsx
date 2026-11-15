import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PalaceProfile, PalaceProfileStatus } from '../bridge/configClient';
import { adminErrorText } from './adminErrorText';
import './PalaceProfilesSettings.css';

const roleNames = ['personal', 'shared', 'about', 'project', 'sessions', 'handoff'] as const;
type RoleName = typeof roleNames[number];
interface ProfileDraft extends Omit<PalaceProfile, 'databases' | 'roles'> {
  readonly draftKey: string; readonly databasesText: string; readonly rolesDefined: boolean; readonly roleDraft: Record<RoleName, string>;
}
interface SavedProfilesSnapshot {
  readonly revision: number; readonly rows: ProfileDraft[]; readonly profileStatus: PalaceProfileStatus;
}
const roleToken = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;
const draftsFrom = (profiles: readonly PalaceProfile[]): ProfileDraft[] => profiles.map((profile) => ({
  name: profile.name, standing: profile.standing, draftKey: crypto.randomUUID(), databasesText: profile.databases?.join('\n') ?? '',
  rolesDefined: profile.roles !== undefined,
  roleDraft: Object.fromEntries(roleNames.map((role) => [role, profile.roles?.[role] ?? ''])) as Record<RoleName, string>,
}));
const cloneDrafts = (profiles: readonly ProfileDraft[]) => profiles.map((profile) => ({ ...profile, roleDraft: { ...profile.roleDraft } }));
function profilesForSave(drafts: readonly ProfileDraft[]): PalaceProfile[] {
  if (drafts.length > 64) throw new Error('Palace profiles can contain at most 64 entries.');
  const names = new Set<string>();
  return drafts.map((profile, index) => {
    if (!profile.name.trim() || profile.name.trim() !== profile.name || /[\p{Cc}]/u.test(profile.name) || new TextEncoder().encode(profile.name).length > 128) {
      throw new Error(`Profile ${index + 1}: use a nonblank, unpadded name of at most 128 UTF-8 bytes without control characters.`);
    }
    if (names.has(profile.name)) throw new Error(`Profile ${index + 1}: this profile name is already listed.`);
    names.add(profile.name);
    const databases = profile.databasesText === '' ? [] : profile.databasesText.split(/\r?\n/);
    if (databases[databases.length - 1] === '' && /\r?\n$/.test(profile.databasesText)) databases.pop();
    if (databases.length > 16) throw new Error(`Profile ${profile.name || index + 1}: at most 16 databases are allowed.`);
    const seen = new Set<string>();
    for (const name of databases) {
      if (name.trim() === '' || name.trim() !== name) throw new Error(`Profile ${profile.name || index + 1}: database names must be nonblank and have no leading or trailing spaces.`);
      if (/[\/\\:\p{Cc}]/u.test(name)) throw new Error(`Profile ${index + 1}: database names cannot contain slashes, colons or control characters.`);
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
  const [latestSaved, setLatestSaved] = useState<SavedProfilesSnapshot | null>(null);
  const [draftBase, setDraftBase] = useState<SavedProfilesSnapshot | null>(null); const [draft, setDraft] = useState<ProfileDraft[]>([]);
  const [busy, setBusy] = useState(false); const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null); const [status, setStatus] = useState<string | null>(null);
  const mounted = useRef(false); const readSequence = useRef(0);
  // A preserved draft stays an intentional edit until saved or discarded, even
  // if it is manually reverted to its older base after a newer saved read.
  const dirty = latestSaved !== draftBase || JSON.stringify(draftBase?.rows ?? []) !== JSON.stringify(draft);
  const revision = draftBase?.revision ?? 0;
  const profileStatus = latestSaved?.profileStatus;
  const hasDraft = useRef(dirty); hasDraft.current = dirty;
  const loadSaved = (snapshot: SavedProfilesSnapshot) => { setDraftBase(snapshot); setDraft(cloneDrafts(snapshot.rows)); };
  const read = async (preserveDraft: boolean, announce = true, savedRevision?: number) => {
    const sequence = ++readSequence.current;
    setRefreshing(true); setError(null);
    try {
      const view = await client.readConfig();
      if (!mounted.current || sequence !== readSequence.current) return;
      const snapshot = { revision: view.revision, rows: draftsFrom(view.palace_profile_status.desired), profileStatus: view.palace_profile_status };
      setLatestSaved(snapshot);
      if (preserveDraft && hasDraft.current) {
        setStatus(`Unsaved edits kept at base revision ${revision}. Current saved configuration is revision ${view.revision}; discard edits to load it.`);
        return;
      }
      loadSaved(snapshot);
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
  const save = async (retrySaved = false) => {
    const snapshot = retrySaved ? latestSaved : draftBase;
    if (retrySaved && !snapshot) return;
    setBusy(true); setError(null); setStatus(null);
    try {
      const profiles = profilesForSave(retrySaved && snapshot ? snapshot.rows : draft);
      // Retry validates the saved list, then sends that exact observed value,
      // not the editor's older base or a reconstructed/normalized replacement.
      const desired = retrySaved && snapshot ? snapshot.profileStatus.desired : profiles;
      const receipt = await client.applyConfig({ expected_revision: snapshot?.revision ?? 0, patch: { palace_profiles: desired } });
      if (receipt.outcome !== 'applied' || receipt.resulting_revision === null) { setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      if (!mounted.current) return;
      // The earlier read is now known to predate this save. Until readback
      // succeeds it must not supply Discard or a purported saved-value retry.
      setLatestSaved(null);
      const messages = [`Palace profiles saved at revision ${receipt.resulting_revision}.`];
      if (receipt.consumer_errors.length) messages.push(`Consumer reported: ${receipt.consumer_errors.join(' · ')}`);
      await read(false, false, receipt.resulting_revision);
      if (mounted.current) setStatus(messages.join(' '));
    } catch (cause) { setError(adminErrorText(cause, 'Palace profiles could not be saved.')); }
    finally { if (mounted.current) setBusy(false); }
  };
  const locked = busy || refreshing;
  const retry = profileStatus && (profileStatus.apply_pending || !profileStatus.desired_matches_effective);
  const editorStatus = !latestSaved ? `Saved settings need readback; editor based on revision ${revision}`
    : dirty ? `Unsaved changes · based on revision ${revision}` : `Saved configuration revision ${revision}`;
  return <section className="palaceProfiles" aria-labelledby="palace-profiles-heading">
    <header><h2 id="palace-profiles-heading">Palace bootstrap profiles</h2><p title="Configure literal database names for the six bootstrap roles.">Map each bootstrap role to an exact database name.</p></header>
    <div className="palaceProfiles__list">{draft.map((profile) => <ProfileEditor key={profile.draftKey} profile={profile} disabled={locked} onChange={(next) => setDraft((items) => items.map((item) => item.draftKey === profile.draftKey ? next : item))} onRemove={() => setDraft((items) => items.filter((item) => item.draftKey !== profile.draftKey))} />)}</div>
    <div className="palaceProfiles__actions"><span>{editorStatus}</span><button type="button" disabled={locked} onClick={() => void read(true)}>{refreshing ? 'Reloading…' : 'Reload saved settings'}</button><button type="button" disabled={locked} onClick={() => setDraft((items) => [...items, blankProfile()])}>Add profile</button><button type="button" disabled={locked || !dirty || !latestSaved} onClick={() => { if (latestSaved) { loadSaved(latestSaved); setError(null); setStatus(`Loaded saved Palace profiles at revision ${latestSaved.revision}.`); } }}>Discard</button><button className="palaceProfiles__primary" type="button" disabled={locked || !dirty} onClick={() => void save()}>{busy ? 'Saving…' : 'Save profiles'}</button></div>
    {profileStatus && <p role="status">Saved revision {latestSaved?.revision}: {nativeStatusText(profileStatus)}</p>}
    {retry && !dirty && <button type="button" disabled={locked} onClick={() => void save(true)}>Retry saved profiles</button>}
    {error && <p className="palaceProfiles__error" role="alert"><CodedMessage text={error} /></p>}{status && <p role="status">{status}</p>}
  </section>;
}

function nativeStatusText(value: PalaceProfileStatus): string {
  const native = value.native_state === 'available' ? `Native catalog revision ${value.native_revision} is available.`
    : value.native_state === 'last_known' ? `The native catalog cannot be read. Its last known revision is ${value.native_revision}.`
      : 'Native profile routing is unavailable.';
  if (value.cause === 'saved_profiles_invalid') return `${native} Saved profiles contain an invalid name. Correct the profile names in the editor and save them; no saved profiles have been erased.`;
  if (value.apply_pending) return `${native} Profiles are saved but not yet effective. Retry the saved profiles after correcting the reported problem. Cause: ${value.cause || 'application pending'}.`;
  if (!value.desired_matches_effective) return `${native} Saved profiles differ from the native catalog. The native catalog remains authoritative; saving explicitly applies the editor's list. Cause: ${value.cause || 'not synchronized'}.`;
  return `${native} Saved profiles match the effective native profiles.`;
}
