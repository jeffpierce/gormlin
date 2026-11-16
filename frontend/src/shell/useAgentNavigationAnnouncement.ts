import { useEffect, useRef } from 'react';
import type { BrowserViewState } from '../browser/browserControl';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { useAnnouncer } from './useAnnouncer';

/** The site a page belongs to: its host for a web page, empty for anything else (a blank or local page). */
function siteOf(url: string | undefined): string {
  if (url === undefined || url === '') return '';
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' ? parsed.hostname : '';
  } catch {
    return '';
  }
}

/** One agent's hold on the browser: where it took over, and the sites already announced. */
interface Drive {
  readonly operationId: string;
  readonly startSite: string;
  readonly announced: Set<string>;
}

function report(decision: string, cause: string, operationId: string, tabId: string): void {
  reportActiveUIEvent({ level: 'debug', event: 'shell.announce.agent_navigation', surface: 'shell',
    operation_id: operationId, fields: { decision, cause, tab_id: tabId } });
}

/**
 * An agent taking the browser to a site the person did not send it to is announced assertively,
 * because it can change what the person does next. Only while an agent holds the browser: the
 * person's own navigation is never announced. The site the browser showed when the agent took
 * over is the person's, and each other site is announced once per hold, not once per page.
 */
export function useAgentNavigationAnnouncement(state: BrowserViewState): void {
  const { announce } = useAnnouncer();
  const drive = useRef<Drive | null>(null);
  const lastSite = useRef('');
  const owner = state.input_owner;
  const agentOperation = owner.state === 'agent' && owner.owner !== null ? owner.owner.operation_id : '';
  const handingOver = owner.state === 'transition';
  const site = siteOf(state.url);
  const tabId = state.active_tab_id;
  useEffect(() => {
    const previousSite = lastSite.current;
    lastSite.current = site;
    if (handingOver) return; // the hold is changing hands; neither side moved the browser yet
    if (agentOperation === '') { drive.current = null; return; }
    if (drive.current?.operationId !== agentOperation) {
      drive.current = { operationId: agentOperation, startSite: previousSite || site, announced: new Set() };
    }
    if (site === previousSite) return;
    const current = drive.current;
    if (site === '') { report('skipped', 'not_a_web_site', agentOperation, tabId); return; }
    if (site === current.startSite) { report('skipped', 'site_the_person_left_it_on', agentOperation, tabId); return; }
    if (current.announced.has(site)) { report('skipped', 'site_already_announced', agentOperation, tabId); return; }
    current.announced.add(site);
    announce('assertive', `Agent opened ${site}.`);
    report('announced', 'agent_moved_the_browser', agentOperation, tabId);
  }, [agentOperation, announce, handingOver, site, tabId]);
}
