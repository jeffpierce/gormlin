import type { ReactElement } from 'react';
import { Toggle } from '../primitives/form';
import '../../../internal/browser/home/home.css';
import './BrowserPrivateHome.css';

export function isPrivateHomeAddress(url?: string): boolean {
  return url?.split('#', 1)[0] === 'gormlin://home/private/';
}

export function PrivateTabIcon(): ReactElement {
  return <span className="browser-private-icon" aria-hidden="true" title="Private tab" />;
}

export function BrowserPrivateHome({ readable, disabled, onChange, popupsBlocked, popupSettingDisabled, onPopupSettingChange }: {
  readonly readable: boolean;
  readonly disabled: boolean;
  readonly onChange: (readable: boolean) => void;
  readonly popupsBlocked: boolean;
  readonly popupSettingDisabled: boolean;
  readonly onPopupSettingChange: (blocked: boolean) => void;
}): ReactElement {
  // The native document stays loaded underneath. Its window is clipped out of
  // this shell-owned rectangle so a page cannot operate the privacy switch.
  return <section className="browser-private-home home-theme" aria-label="Private Home" data-browser-overlay data-browser-overlay-rect>
    <div className="home-page">
      <div className="home-card">
        <div className="home-icon" aria-hidden="true"><span className="home-moon" /></div>
        <h1>Private Home</h1>
        <p>Gormlin won’t save browsing history, cookies, site data, or form entries from private tabs in your browser profile. All private tabs share one session that ends when you close the last private tab.</p>
        <p>Websites you visit, your employer or school, your network administrator, and your internet provider can still see your activity. Gormlin blocks downloads and bookmark creation in private tabs.</p>
        <p>AI agents can read this tab while “Agents can read this tab” is on.</p>
        <div className="browser-private-home__settings">
          <Toggle
            label="Agents can read this tab"
            checked={readable}
            disabled={disabled}
            onClick={(event) => { event.preventDefault(); onChange(!readable); }}
          />
          <Toggle
            label="Block popups in private tabs"
            description="Applies to all private tabs."
            checked={popupsBlocked}
            disabled={popupSettingDisabled}
            onClick={(event) => { event.preventDefault(); onPopupSettingChange(!popupsBlocked); }}
          />
        </div>
      </div>
    </div>
  </section>;
}

export function BrowserPrivatePopupNotice({ disabled, onAllow }: {
  readonly disabled: boolean;
  readonly onAllow: () => void;
}): ReactElement {
  return <div className="browser-private-popup-notice">
    <span role="status">Popup blocked in private tab</span>
    <button type="button" disabled={disabled} onClick={onAllow}>Allow popups in private tabs</button>
  </div>;
}
