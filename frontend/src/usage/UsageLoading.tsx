import type { ReactElement } from 'react';
import './UsageLoading.css';

/** The first-load state of the usage modal: a 14px spinner, a line, and skeleton rows. */
export function UsageLoading(): ReactElement {
  return <div className="usageLoading" role="status" aria-busy="true">
    <p className="usageLoading__line"><span className="usageLoading__spinner" aria-hidden="true" />Loading token data…</p>
    <div className="usageLoading__rows" aria-hidden="true"><span /><span /><span /></div>
  </div>;
}

export default UsageLoading;
