import type { ReachRule } from '../bridge/secureBrowsingClient';

/** One reach rule being edited: origins are one per line until saved. */
export interface ReachDraft { readonly role: string; readonly origins: string }

export const reachDrafts = (rules: readonly ReachRule[]): ReachDraft[] =>
  rules.map((rule) => ({ role: rule.role, origins: rule.origins.join('\n') }));

/** Lines become origins as typed, minus surrounding spaces; the host validates each one. */
export const reachRules = (drafts: readonly ReachDraft[]): ReachRule[] =>
  drafts.map((draft) => ({ role: draft.role, origins: draft.origins.split(/\r?\n/).map((line) => line.trim()).filter((line) => line !== '') }));

export function SecureBrowsingReach({ drafts, disabled, onChange }: {
  readonly drafts: readonly ReachDraft[]; readonly disabled: boolean; readonly onChange: (next: ReachDraft[]) => void;
}) {
  const set = (index: number, next: ReachDraft) => onChange(drafts.map((item, at) => at === index ? next : item));
  return <fieldset className="secureBrowsing__reach" disabled={disabled}>
    <legend>Reach</legend>
    <p className="secureBrowsing__help">Which sites each role may open in a secure tab.</p>
    <p className="secureBrowsing__help" title="A role is an app role's Value from the identity provider. A signed-in person reaches the origins of every role they hold; the identity provider's own sign-in pages are always reachable.">Each origin is https://host or https://host:port, one per line, with no path.</p>
    {drafts.length === 0 && <p className="secureBrowsing__help">No roles yet. While SSO is configured and no role lists an origin, signed-in secure tabs reach only the sign-in pages.</p>}
    {drafts.map((draft, index) => <div key={index} className="secureBrowsing__rule">
      <label>Role<input value={draft.role} spellCheck={false} autoComplete="off" placeholder="Claims.Reader" onChange={(event) => set(index, { ...draft, role: event.target.value })} /></label>
      <label>Origins, one per line<textarea rows={Math.max(2, draft.origins.split('\n').length)} spellCheck={false} value={draft.origins}
        placeholder="https://claims.example.com" onChange={(event) => set(index, { ...draft, origins: event.target.value })} /></label>
      <button type="button" onClick={() => onChange(drafts.filter((_, at) => at !== index))}>Remove role</button>
    </div>)}
    <button type="button" className="secureBrowsing__add" onClick={() => onChange([...drafts, { role: '', origins: '' }])}>Add role</button>
  </fieldset>;
}
