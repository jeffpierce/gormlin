import { useEffect, useRef, useState, type ReactElement } from 'react';
import { webmcpFailure } from '../bridge/webmcpClient';
import type { WebMCPActiveTab, WebMCPGrantView, WebMCPSiteTool } from '../bridge/generated/webmcp.gen';
import { AnnotationChips, GRANT_LABEL } from './WebMCPChips';
import { useWebMCP } from './useWebMCPState';
import { Badge } from '../primitives/badge';
import './WebMCPSiteTools.css';

// The causes a shown tab can carry (internal/webmcp registry.go, handle_page.go, sink.go); the code itself stays in the host log.
const WHY: Record<string, string> = {
  insecure_context: 'This page is not a secure context, so it cannot offer tools.',
  not_installed: 'This page has not reported any tools.',
  registry_full: 'Too many tabs are reporting tools; this one is not tracked.',
  renderer_gone: 'The page process ended.',
  degraded: 'The tool list may be out of date; calls are refused until the page reloads.',
};

function Reason({ tab }: { readonly tab: WebMCPActiveTab }): ReactElement | null {
  if (tab.registry_state === 'ready') return null;
  const label = tab.registry_state === 'insecure' ? 'Insecure page' : tab.registry_state === 'degraded' ? 'Degraded' : 'No tools';
  const why = WHY[tab.cause ?? ''];
  return <p className="webmcpSiteTools__reason" role="status">{label}.{why ? ` ${why}` : ''}</p>;
}

/** How a tool runs, in words: a page script, or a page form the agent fills (and submits only when the form says so). */
function toolKind(tool: WebMCPSiteTool): string {
  if (tool.kind === 'imperative') return 'Page script';
  return tool.autosubmit ? 'Page form, submits itself' : 'Page form, you submit it';
}

/**
 * Toolbar button and popover: the active tab's tools and the grants stored for its site.
 * The popover is one of the browser's panels: opening it closes the others, and a click
 * outside it or in the page closes it (useBrowserPanels).
 */
export function WebMCPSiteTools({ open, onOpenChange }: { readonly open: boolean; readonly onOpenChange: (open: boolean) => void }): ReactElement | null {
  const view = useWebMCP();
  const [busy, setBusy] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const button = useRef<HTMLButtonElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (open) heading.current?.focus(); else setMessage(null); }, [open]);
  if (!view) return null;
  const close = (): void => { onOpenChange(false); button.current?.focus(); };
  // Before the host has ever reported, there is nothing to show.
  if (view.state === null) return null;
  const tab = view.state.active ?? null;
  // A page that reports no tools, on a site with no stored decisions, has nothing to show, so the button is not drawn.
  if (tab?.registry_state === 'none' && tab.grants.length === 0) return null;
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
    <button ref={button} type="button" className="webmcpSiteTools__button browser-chrome__icon-button target-size" aria-expanded={open} aria-haspopup="dialog" data-browser-panel="site_tools-toggle"
      aria-label={label} title={label} onClick={() => (open ? close() : onOpenChange(true))}><svg className="webmcpSiteTools__icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><path d="M9.6 2.4a3.4 3.4 0 0 0-3.1 4.6L2.6 11a1.3 1.3 0 0 0 1.8 1.8l3.9-3.9a3.4 3.4 0 0 0 4.6-3.1l-2 1.1-1.6-.4-.4-1.6z" /></svg>{(tab?.tools.length ?? 0) > 0 && <Badge count={tab?.tools.length ?? 0} size="xs" className="webmcpSiteTools__badge" />}</button>
    {open && <section className="webmcpSiteTools__panel" role="dialog" aria-label="Site tools" data-browser-panel="site_tools" data-browser-overlay="site-tools" data-browser-overlay-rect="site-tools"
      onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); } }}>
      <header><h2 ref={heading} tabIndex={-1}>SITE TOOLS</h2><button type="button" onClick={close}>Close</button></header>
      {tab === null ? <p className="webmcpSiteTools__reason">There is no active tab.</p> : <>
        <p className="webmcpSiteTools__origin"><code>{tab.origin ?? '(this page has no origin)'}</code></p>
        <Reason tab={tab} />
        {tab.registry_state === 'ready' && tab.tools.length === 0 && <p className="webmcpSiteTools__reason">This page registered no tools.</p>}
        {tab.tools.length > 0 && <ul className="webmcpSiteTools__tools" aria-label="Tools on this page">
          {tab.tools.map((tool) => <li key={tool.name}>
            <span className="webmcpSiteTools__name"><code>{tool.name}</code>{tool.title ? ` ${tool.title}` : ''}</span>
            <span className="webmcpSiteTools__meta">{toolKind(tool)} · {GRANT_LABEL[tool.grant]}</span>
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
