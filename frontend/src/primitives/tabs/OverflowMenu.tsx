import type { ReactElement, RefObject } from 'react';
import type { TabId, TabItem } from './types';
import { tabLabel, tabSlot } from './utils';

export interface OverflowMenuProps {
  hiddenTabs: readonly TabItem[];
  activeTabId: TabId | undefined;
  open: boolean;
  nativePageOverlay?: boolean;
  buttonRef: RefObject<HTMLButtonElement>;
  onToggle: () => void;
  onSelect: (tabId: TabId) => void;
}

export function OverflowMenu({
  hiddenTabs,
  activeTabId,
  open,
  nativePageOverlay = false,
  buttonRef,
  onToggle,
  onSelect,
}: OverflowMenuProps): ReactElement {
  return (
    <div className="tabs__overflow-wrap">
      <button
        ref={buttonRef}
        type="button"
        className="tabs__overflow-button"
        aria-label={`${hiddenTabs.length} more tabs`}
        aria-haspopup="menu"
        aria-expanded={open}
        data-overflow-count={hiddenTabs.length}
        onClick={onToggle}
      >
        <span aria-hidden="true">+{hiddenTabs.length}</span>
        <span className="tabs__chevron" aria-hidden="true" />
      </button>
      {open ? (
        <div className="tabs__overflow-menu" role="menu" data-browser-overlay-rect={nativePageOverlay ? 'tab-overflow-menu' : undefined}>
          {hiddenTabs.map((tab) => {
            const stateSlot = tabSlot(tab);
            return (
              <button
                key={tab.id}
                type="button"
                role="menuitem"
                className="tabs__overflow-item"
                data-tone={tab.tone}
                aria-label={tab.tone === 'private' ? tab.ariaLabel : undefined}
                disabled={tab.disabled}
                aria-current={
                  tab.id === activeTabId ? 'true' : undefined
                }
                onClick={() => onSelect(tab.id)}
              >
                <span className="tabs__tab-label">{tabLabel(tab)}</span>
                {stateSlot !== undefined && stateSlot !== null ? (
                  <span className="tabs__tab-slot">{stateSlot}</span>
                ) : null}
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
