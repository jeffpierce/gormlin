import { useEffect, useId, useRef, useState } from 'react';
import type { PalaceClient } from '../bridge/palaceClient';
import type { HostClient } from '../bridge/client';
import { createPushedReadController } from '../bridge/stateTopic';
import type { RequestPolicyClient, PalaceProfile } from '../bridge/configClient';
import type { PalaceBootstrapRequest, PalaceBootstrapResponse, PalaceBootstrapScope } from '../bridge/generated/palace.gen';
import { adminErrorText } from './adminErrorText';
import { MemoryBootstrapResult } from './MemoryBootstrapResult';
import './memoryBootstrap.css';

const roles = ['personal', 'shared', 'about', 'project', 'sessions', 'handoff'] as const;
const limits = [{ key: 'session_limit', name: 'Sessions', value: 3 }, { key: 'project_limit', name: 'Project', value: 6 },
  { key: 'recent_limit', name: 'Recent personal', value: 6 }, { key: 'context_limit', name: 'Shared and about', value: 3 }] as const;
type LimitKey = typeof limits[number]['key'];
export type OrientationClient = PalaceClient & Pick<RequestPolicyClient, 'readConfig'> & Pick<HostClient, 'subscribeEvents' | 'uiEvent'>;

export function MemoryBootstrap({ client }: { readonly client: OrientationClient }) {
  const heading = useId();
  const [profiles, setProfiles] = useState<readonly PalaceProfile[]>([]);
  const [profile, setProfile] = useState('');
  const [scope, setScope] = useState<PalaceBootstrapScope>({});
  const [bounds, setBounds] = useState<Record<LimitKey, number>>({ session_limit: 3, project_limit: 6, recent_limit: 6, context_limit: 3 });
  const [profileError, setProfileError] = useState('');
  const [profileStatus, setProfileStatus] = useState('');
  const [error, setError] = useState('');
  const [loadingProfiles, setLoadingProfiles] = useState(false);
  const [pending, setPending] = useState(false);
  const [reply, setReply] = useState<PalaceBootstrapResponse | null>(null);
  const epoch = useRef(0); const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; epoch.current++; }; }, []);
  const readTurn = useRef(0);
  const loadProfiles = async () => {
    const turn = ++epoch.current; readTurn.current++;
    setLoadingProfiles(true); setPending(false); setProfileError(''); setProfileStatus(''); setReply(null);
    try {
      const saved = await client.readConfig();
      if (!mounted.current || turn !== epoch.current) return;
      setProfiles(saved.palace_profiles ?? []);
      setProfile((current) => saved.palace_profiles?.some((item) => item.name === current) ? current : '');
      const status = saved.palace_profile_status;
      setProfileStatus(status?.cause || (status?.apply_pending ? 'Profile changes are pending. Orientation uses the currently effective profile catalog.' : ''));
    } catch (cause) {
      if (mounted.current && turn === epoch.current) { setProfiles([]); setProfile(''); setProfileError(adminErrorText(cause, 'Profiles could not be read. Explicit role routing is still available.')); }
    } finally { if (mounted.current && turn === epoch.current) setLoadingProfiles(false); }
  };
  useEffect(() => { void loadProfiles(); }, [client]);
  // Profiles saved elsewhere reach this list by push. Unlike Reload this changes only the profile catalog and status: it keeps the typed
  // roles and limits, does not lock the form, and leaves the orientation reply on screen (it never touches epoch, which owns reply and run).
  useEffect(() => createPushedReadController(client, 'config', async () => {
    const turn = ++readTurn.current;
    try {
      const saved = await client.readConfig();
      if (!mounted.current || turn !== readTurn.current) return;
      setProfiles(saved.palace_profiles ?? []);
      setProfile((current) => saved.palace_profiles?.some((item) => item.name === current) ? current : '');
      const status = saved.palace_profile_status;
      setProfileStatus(status?.cause || (status?.apply_pending ? 'Profile changes are pending. Orientation uses the currently effective profile catalog.' : ''));
    } catch (cause) {
      void client.uiEvent({ level: 'warn', event: 'admin.memory_bootstrap.push_read_failed', surface: 'admin', cause: cause instanceof Error ? cause.message : 'read_failed', fields: { effect: 'profile list left as it was' } }).catch(() => undefined);
    }
  }, { initialRead: false, minGapMs: 1000 }).dispose, [client]);
  const changed = () => { epoch.current++; setReply(null); setError(''); };
  const run = async () => {
    const turn = ++epoch.current;
    setPending(true); setError(''); setReply(null);
    const route = Object.fromEntries(roles.filter((role) => scope[role]).map((role) => [role, scope[role]]));
    const request: PalaceBootstrapRequest = { ...bounds, ...(profile ? { profile } : {}), ...(Object.keys(route).length ? { scope: route } : {}) };
    try {
      const result = await client.palaceBootstrap(request);
      if (mounted.current && turn === epoch.current) setReply(result);
    } catch (cause) { if (mounted.current && turn === epoch.current) setError(adminErrorText(cause, 'Orientation could not be read.')); }
    finally { if (mounted.current && turn === epoch.current) setPending(false); }
  };
  const locked = pending || loadingProfiles;
  return <section className="memoryBootstrap" aria-labelledby={heading} aria-busy={locked}>
    <h2 id={heading}>Session orientation</h2>
    <p title="This does not search, check messages, or change memories. Blank role fields keep the profile baseline.">Read a profile or explicit role databases.</p>
    <div className="memoryBootstrap__controls"><label>Configured profile<select value={profile} disabled={locked || !!profileError} onChange={(event) => { changed(); setProfile(event.target.value); }}><option value="">Explicit roles only</option>{profiles.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}</select></label><button type="button" disabled={locked} onClick={() => void loadProfiles()}>{loadingProfiles ? 'Loading profiles…' : 'Reload profiles'}</button></div>
    {profileError && <p role="alert">{profileError}</p>}{profileStatus && <p>{profileStatus}</p>}
    <fieldset disabled={locked}><legend>Explicit role overrides</legend><div className="memoryBootstrap__fields">{roles.map((role) => <label key={role}>{role}<input value={scope[role] ?? ''} onChange={(event) => { changed(); setScope((old) => ({ ...old, [role]: event.target.value })); }} placeholder="Exact database name" maxLength={64} autoComplete="off" /></label>)}</div></fieldset>
    <fieldset disabled={locked}><legend>Entries per arm (0–25)</legend><div className="memoryBootstrap__fields">{limits.map((limit) => <label key={limit.key}>{limit.name}<input type="number" min={0} max={25} step={1} value={Number.isFinite(bounds[limit.key]) ? bounds[limit.key] : ''} onChange={(event) => { changed(); setBounds((old) => ({ ...old, [limit.key]: event.target.valueAsNumber })); }} /></label>)}</div></fieldset>
    <button type="button" disabled={locked || limits.some((limit) => !Number.isInteger(bounds[limit.key]) || bounds[limit.key] < 0 || bounds[limit.key] > 25)} onClick={() => void run()}>{pending ? 'Reading orientation…' : 'Read orientation'}</button>
    <div role="status" aria-live="polite">{pending ? 'Reading the selected role databases.' : reply ? reply.complete ? 'Orientation complete.' : 'Orientation incomplete. Review each role notice.' : ''}</div>
    {error && <p role="alert">{error}</p>}{reply && <MemoryBootstrapResult key={epoch.current} client={client} reply={reply} />}
  </section>;
}
