import { useEffect, useRef, useState, type ReactElement } from 'react';
import { webmcpFailure } from '../bridge/webmcpClient';
import type { WebMCPActiveTab, WebMCPGrantView } from '../bridge/generated/webmcp.gen';
import { AnnotationChips, GRANT_LABEL } from './WebMCPChips';
import { useWebMCP } from './useWebMCPState';
import './WebMCPSiteTools.css';

const WHY: Record<string, string> = {
  insecure_context: 'This page is not a secure context, so it cannot offer tools.',
  scheme_unsupported: 'This kind of page cannot offer tools.',
  not_installed: 'This page has not reported any tools.',
  registry_full: 'Too many tabs are reporting tools; this one is not tracked.',
  renderer_gone: 'The page process ended.',
  degraded: 'The tool list may be out of date; calls are refused until the page reloads.',
  origin_too_long: 'The page address is too long to track tools for.',
  no_active_tab: 'There is no active tab.',
};

function Reason({ tab }: { readonly tab: WebMCPActiveTab }): ReactElement | null {
  if (tab.registry_state === 'ready') return null;
  const label = tab.registry_state === 'insecure' ? 'Insecure page' : tab.registry_state === 'degraded' ? 'Degraded' : 'Unavailable';
  return <p className="webmcpSiteTools__reason" role="status">{label}{tab.cause ? ` (${tab.cause})` : ''}. {WHY[tab.cause ?? ''] ?? ''}</p>;
}

/** Toolbar button and popover: the active tab's tools and the grants stored for its site. */
export function WebMCPSiteTools(): ReactElement | null {
  const view = useWebMCP();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const button = useRef<HTMLButtonElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (open) heading.current?.focus(); }, [open]);
  if (!view) return null;
  const close = (): void => { setOpen(false); setMessage(null); button.current?.focus(); };
  const tab = view.state?.active ?? null;
  // A tab with nothing to report (for example a data: URL) has no site tools to show, so the button is not drawn.
  if (tab?.registry_state === 'none') return null;
  // Before the host has ever reported, there is nothing to show.
  if (view.state === null) return null;
  const label = `Site tools (${tab?.tools.length ?? 0})`;

  const forget = async (grant: WebMCPGrantView): Promise<void> => {
    if (!tab?.origin || busy) return;
    setBusy(grant.tool); setMessage(null);
    try {
      const reply = await view.client.forgetWebMCPGrant({ origin: tab.origin, tool: grant.tool, command_id: crypto.randomUUID() });
      setMessage(reply.outcome === 'removed' ? `Forgot the stored decision for ${grant.tool}.`
        : `gormlin.json still supplies the decision for ${grant.tool}; edit that file to remove it.`);
    } catch (cause) { setMessage(webmcpFailure(cause).text); }
    finally { setBusy(null); await view.refresh(); }
  };

  return <span className="webmcpSiteTools">
    <button ref={button} type="button" className="webmcpSiteTools__button target-size" aria-expanded={open} aria-haspopup="dialog"
      aria-label={label} title={label} onClick={() => (open ? close() : setOpen(true))}><svg className="webmcpSiteTools__icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><path d="M9.6 2.4a3.4 3.4 0 0 0-3.1 4.6L2.6 11a1.3 1.3 0 0 0 1.8 1.8l3.9-3.9a3.4 3.4 0 0 0 4.6-3.1l-2 1.1-1.6-.4-.4-1.6z" /></svg><span className="webmcpSiteTools__text">Site tools </span><span className="webmcpSiteTools__count">({tab?.tools.length ?? 0})</span></button>
    {open && <section className="webmcpSiteTools__panel" role="dialog" aria-label="Site tools" data-browser-overlay="site-tools" data-browser-overlay-rect="site-tools"
      onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); } }}>
      <header><h2 ref={heading} tabIndex={-1}>SITE TOOLS</h2><button type="button" onClick={close}>Close</button></header>
      {tab === null ? <p className="webmcpSiteTools__reason">There is no active tab.</p> : <>
        <p className="webmcpSiteTools__origin"><code>{tab.origin ?? '(this page has no origin)'}</code></p>
        <Reason tab={tab} />
        {tab.registry_state === 'ready' && tab.tools.length === 0 && <p className="webmcpSiteTools__reason">This page registered no tools.</p>}
        {tab.tools.length > 0 && <ul className="webmcpSiteTools__tools" aria-label="Tools on this page">
          {tab.tools.map((tool) => <li key={tool.name}>
            <span className="webmcpSiteTools__name"><code>{tool.name}</code>{tool.title ? ` ${tool.title}` : ''}</span>
            <span className="webmcpSiteTools__meta">{tool.kind}{tool.autosubmit ? ', autosubmit' : ''} · {GRANT_LABEL[tool.grant]}</span>
            <AnnotationChips annotations={tool.annotations} />
          </li>)}
        </ul>}
        {tab.grants.length > 0 && <>
          <h3>Stored decisions</h3>
          {tab.grants_overridden_by_gormlin_json && <p className="webmcpSiteTools__reason">gormlin.json supplies this site&apos;s decisions, so Forget cannot remove them.</p>}
          <ul className="webmcpSiteTools__grants">
            {tab.grants.map((grant) => <li key={grant.tool}>
              <span><code>{grant.tool}</code>: {grant.decision === 'allow' ? 'always allowed' : 'denied'}{grant.hand_edited ? ' (hand-edited, not answered here)' : ''}</span>
              <button type="button" disabled={busy !== null || !tab.origin || tab.grants_overridden_by_gormlin_json} aria-label={`Forget the decision for ${grant.tool}`}
                onClick={() => void forget(grant)}>Forget</button>
            </li>)}
          </ul>
        </>}
      </>}
      {message && <p className="webmcpSiteTools__reason" role="status">{message}</p>}
    </section>}
  </span>;
}
