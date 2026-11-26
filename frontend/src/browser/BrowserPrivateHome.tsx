import type { ReactElement } from 'react';
import { Toggle } from '../primitives/form';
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
  return <section className="browser-private-home" aria-label="Private Home" data-browser-overlay data-browser-overlay-rect>
    <div className="browser-private-home__card">
      <PrivateTabIcon />
      <h1>Private Home</h1>
      <p>Private browsing keeps history, cookies and site data off disk, separate from normal browsing. Closing the last private tab clears the session.</p>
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
