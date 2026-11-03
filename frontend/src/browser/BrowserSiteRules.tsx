import type { ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { permissionLabel } from './browserPageAccessState';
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

/** Saved site permission decisions, opened from the browser menu; Forget makes the site ask again. */
export function BrowserSiteRules({ rules, disabled, onAction, onClose }: BrowserSiteRulesProps): ReactElement {
  return <section data-browser-panel="site_rules" className="browser-page-access__rules" aria-label="Saved site permissions">
    <header><strong>Saved site permissions ({rules.length})</strong>
      <button type="button" aria-label="Close saved site permissions" onClick={onClose}>Close</button></header>
    {rules.length === 0 ? <p className="browser-page-access__note">No saved decisions. Choosing Always allow or Block on a prompt saves one here.</p>
      : <ul>{rules.map((r) => <li key={`${r.origin}|${r.permission}`}>
        <span title={r.origin}>{hostOf(r.origin)}: {permissionLabel(r.permission)}</span><b>{r.decision === 'allow' ? 'Allowed' : r.decision === 'block' ? 'Blocked' : 'Unreadable'}</b>
        <button type="button" disabled={disabled} onClick={() => onAction('page_permission_forget', undefined, { origin: r.origin, permission: r.permission })}>Forget</button>
      </li>)}</ul>}
  </section>;
}
