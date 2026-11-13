import type { ReactElement } from 'react';
import { PlusIcon } from './browserChromeIcons';
import { SecureTabIcon } from './BrowserSecureStatusLine';
import { chordText } from './browserChord';

export interface BrowserNewTabButtonsProps { readonly onNewTab: () => void; readonly onNewSecureTab: () => void; }

/** The two buttons that end the tab strip: a normal new tab and a secure (in-memory profile) new tab. */
export function BrowserNewTabButtons({ onNewTab, onNewSecureTab }: BrowserNewTabButtonsProps): ReactElement {
  return <>
    <button type="button" className="browser-chrome__new-tab target-size" aria-label="Open new tab" onClick={onNewTab}><PlusIcon /></button>
    <button type="button" className="browser-chrome__new-tab browser-chrome__new-secure-tab target-size" aria-label="New secure tab" title={`New secure tab (${chordText('Shift+N')})`} onClick={onNewSecureTab}><SecureTabIcon /></button>
  </>;
}
