import type { ReactElement } from 'react';
import type { WebMCPToolAnnotations as WebMCPAnnotations, WebMCPGrant } from '../bridge/generated/webmcp.gen';
import './WebMCPChips.css';

const CLAIMS: readonly [keyof WebMCPAnnotations, string][] = [
  ['read_only', 'read-only'], ['untrusted_content', 'untrusted content'], ['consequential', 'consequential'], ['debugging', 'debugging'],
];

/** The page's own claims about a tool. They are labelled as claims because a site can misstate them. */
export function AnnotationChips({ annotations }: { readonly annotations: WebMCPAnnotations }): ReactElement | null {
  const claimed = CLAIMS.filter(([key]) => annotations[key]);
  if (claimed.length === 0) return null;
  return <ul className="webmcpChips" aria-label="Claims made by the site">
    {claimed.map(([key, label]) => <li key={key} className="webmcpChips__chip">site claim: {label}</li>)}
  </ul>;
}

export const GRANT_LABEL: Record<WebMCPGrant, string> = {
  ask: 'Asks first',
  allow: 'Always allowed',
  allow_stale: 'Changed since allowed, asks first',
  deny: 'Denied',
};
