import { useLayoutEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import './a11y.css';

/** DOM id of the polite live region. Exported so useAnnouncer can target it. */
export const ANNOUNCER_POLITE_ID = 'gormlin-announcer';
/** DOM id of the assertive live region. Exported so useAnnouncer can target it. */
export const ANNOUNCER_ASSERTIVE_ID = 'gormlin-alert';

/**
 * Mounts the two shell live regions in a portal directly under document.body
 * — deliberately OUTSIDE every panel — so neither region is ever made inert
 * by an overlay. The usage modal traps focus and makes the rest of the shell
 * inert; if the regions lived inside a panel they would go silent exactly
 * when a hold or a failure needs to be heard.
 *
 * - `#gormlin-announcer` (polite): focus-zone change, task completed, DAG
 *   finished, artifact landed, surface switched, settings saved.
 * - `#gormlin-alert` (assertive): hold fired, task failed, surface crashed,
 *   cache-write spike, agent navigated somewhere unexpected.
 *
 * The rule: assertive is for what changes what you should do next. An agent
 * finishing is polite; an agent parking on a hold is not.
 *
 * Mount this once, near the app root, alongside <SkipLinks />.
 *
 * Source: design/reference/gormlin-ui-redesign-2026-08-28/README.md:379-383;
 * Gormlin A11y Pass.dc.html:483-497 (region ids, tags and example items).
 */
export function Announcer() {
  const [portalHost, setPortalHost] = useState<HTMLElement | null>(null);

  useLayoutEffect(() => {
    if (typeof document === 'undefined' || document.body === null) return;

    const host = document.createElement('div');
    host.className = 'gormlin-announcer-root';
    host.setAttribute('data-gormlin-announcer-root', '');
    document.body.appendChild(host);
    setPortalHost(host);
    return () => host.remove();
  }, []);

  if (portalHost === null) return null;

  return createPortal(
    <>
      <div
        id={ANNOUNCER_POLITE_ID}
        role="status"
        aria-live="polite"
        aria-atomic="true"
        className="gormlin-visually-hidden"
      />
      <div
        id={ANNOUNCER_ASSERTIVE_ID}
        role="alert"
        aria-live="assertive"
        aria-atomic="true"
        className="gormlin-visually-hidden"
      />
    </>,
    portalHost,
  );
}

export default Announcer;
