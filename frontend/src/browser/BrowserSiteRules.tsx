import type { ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { permissionLabel, permissionRuleNote, securePermissionScopeNote } from './browserPageAccessState';
import type { PagePermissionRule } from './browserClient';

export function hostOf(origin: string): string {
  try { return new URL(origin).host; } catch { return origin; }
}

export interface BrowserSiteRulesProps {
  readonly rules: readonly PagePermissionRule[];
  readonly disabled: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly onClose: () => void;
}

/** Saved ordinary-browsing decisions; Forget removes the remembered choice for future requests. */
export function BrowserSiteRules({ rules, disabled, onAction, onClose }: BrowserSiteRulesProps): ReactElement {
  return <section data-browser-panel="site_rules" className="browser-page-access__rules" aria-label="Saved site permissions">
    <header><strong>Saved site permissions ({rules.length})</strong>
      <button type="button" aria-label="Close saved site permissions" onClick={onClose}>Close</button></header>
    <p className="browser-page-access__note">Saved choices for ordinary browsing. Forget removes a remembered decision for future requests; it does not undo an earlier effect. {securePermissionScopeNote}</p>
    {rules.length === 0 ? <p className="browser-page-access__note">No saved decisions. Choosing Always allow or Block on an ordinary-site prompt saves one here.</p>
      : <ul>{rules.map((r, index) => <li key={`${r.origin}|${r.permission}|${index}`}>
        <span title={r.origin}>{hostOf(r.origin)}: {permissionLabel(r.permission)}{permissionRuleNote(r) && <small>{permissionRuleNote(r)}</small>}</span><b>{permissionRuleNote(r) ? 'Inactive' : r.decision === 'allow' ? 'Allowed' : 'Blocked'}</b>
        <button type="button" disabled={disabled} aria-label={`Forget ${r.permission} for ${r.origin}`} onClick={() => onAction('page_permission_forget', undefined, { origin: r.origin, permission: r.permission })}>Forget</button>
      </li>)}</ul>}
  </section>;
}
