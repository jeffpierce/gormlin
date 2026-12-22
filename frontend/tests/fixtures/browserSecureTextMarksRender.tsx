/*
 * Render entry for the secure text marks test: a permission request, and the
 * browser chrome with a secure or an ordinary tab on stage.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { BrowserChrome } from '../../src/browser/BrowserChrome';
import { BrowserPageAccess } from '../../src/browser/BrowserPageAccess';
import { initialBrowserState, type BrowserPagePermission, type BrowserTab } from '../../src/browser/browserClient';

const noop = (): void => undefined;

export function renderPermission(extra: Partial<BrowserPagePermission>): string {
  const prompt: BrowserPagePermission = { id: '5', tab_id: 'tab-1', origin: 'https://bank.example', permissions: ['camera'],
    scope: 'secure_session', content_revision: 1, media: true, popup: false, ...extra };
  return renderToStaticMarkup(<BrowserPageAccess prompts={[prompt]} popups={[]} rules={[]} rulesOpen={false} onRulesClose={noop}
    activeTabId="tab-1" disabled={false} onAction={noop} />);
}

export function renderChrome(secure: boolean): string {
  const tabs = [{ id: 'tab-1', title: 'Claims', url: 'https://bank.example', secure } as unknown as BrowserTab];
  return renderToStaticMarkup(<BrowserChrome state={{ ...initialBrowserState, tabs, active_tab_id: 'tab-1' }} draft="" onDraftChange={noop}
    searchURLPrefix={null} onSubmit={noop} onAction={noop} navigationDisabled={false} navigationBusy={false} busyActions={new Set()}
    trailCollapsed trailWidth={200} trailMaxWidth={300} onToggleTrail={noop} onTrailWidthChange={noop} onTrailWidthCommit={noop} />);
}
