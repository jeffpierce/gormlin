/*
 * Render entry for the secure dialog test: a secure page's dialog while its
 * protection from screen capture is not proven, and once it is.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { BrowserJSDialog } from '../../src/browser/BrowserJSDialog';
import type { BrowserJSDialog as JSDialog, BrowserTab } from '../../src/browser/browserClient';

export function renderSecureDialog(dialog: JSDialog): string {
  const tabs = [{ id: dialog.tab_id, title: 'Claims' } as unknown as BrowserTab];
  return renderToStaticMarkup(<BrowserJSDialog dialogs={[dialog]} tabs={tabs} activeTabId={dialog.tab_id}
    lockedReason="" onAction={() => undefined} />);
}
