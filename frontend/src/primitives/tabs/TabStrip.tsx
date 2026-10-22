import type {
  KeyboardEvent as ReactKeyboardEvent,
  MutableRefObject,
  ReactElement,
} from 'react';
import type { TabId, TabItem } from './types';
import { tabLabel, tabSlot, tabWidth } from './utils';

export interface TabStripProps {
  tabs: readonly TabItem[];
  idPrefix: string;
  activeTabId: TabId | undefined;
  focusedTabId: TabId | undefined;
  tabRefs: MutableRefObject<Map<TabId, HTMLButtonElement>>;
  onActivate: (tabId: TabId) => void;
  onFocus: (tabId: TabId) => void;
  onKeyDown: (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    tabId: TabId,
  ) => void;
}

export function TabStrip({
  tabs,
  idPrefix,
  activeTabId,
  focusedTabId,
  tabRefs,
  onActivate,
  onFocus,
  onKeyDown,
}: TabStripProps): ReactElement {
  return (
    <div className="tabs__viewport">
      {tabs.map((tab) => {
        const tabDomId = `${idPrefix}-tab-${tab.id}`;
        const panelDomId = `${idPrefix}-panel-${tab.id}`;
        const isActive = tab.id === activeTabId;
        const tabStateSlot = tabSlot(tab);

        return (
          <span key={tab.id} className={`tabs__item${tab.pinned ? ' tabs__item--pinned' : ''}${tab.onClose ? ' tabs__item--closeable' : ''}`} style={{ width: tabWidth(tab, activeTabId) }}>
          <button
            ref={(element) => {
              if (element === null) tabRefs.current.delete(tab.id);
              else tabRefs.current.set(tab.id, element);
            }}
            id={tabDomId}
            className="tabs__tab"
            type="button"
            role="tab"
            aria-selected={isActive}
            aria-controls={panelDomId}
            aria-label={tab.ariaLabel ?? (typeof tabLabel(tab) === 'string' ? String(tabLabel(tab)) : undefined)}
            aria-disabled={tab.disabled ? true : undefined}
            disabled={tab.disabled}
            tabIndex={
              tab.id === focusedTabId && !tab.disabled ? 0 : -1
            }
            style={{ width: '100%' }}
            onFocus={() => onFocus(tab.id)}
            onClick={() => onActivate(tab.id)}
            onKeyDown={(event) => onKeyDown(event, tab.id)}
          >
            {tab.icon !== undefined && <span className="tabs__tab-icon">{tab.icon}</span>}
            <span className={tab.pinned ? 'gormlin-visually-hidden' : 'tabs__tab-label'}>{tabLabel(tab)}</span>
            {tabStateSlot !== undefined && tabStateSlot !== null ? (
              <span className="tabs__tab-slot">{tabStateSlot}</span>
            ) : null}
          </button>
          {tab.onClose && <button type="button" className="tabs__tab-close" tabIndex={-1} disabled={tab.disabled} aria-label={`Close ${tab.ariaLabel ?? (typeof tabLabel(tab) === 'string' ? String(tabLabel(tab)) : 'tab')}`} onClick={tab.onClose}><svg width="10" height="10" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.9" aria-hidden="true"><path d="M3 3l6 6M9 3l-6 6" /></svg></button>}
          </span>
        );
      })}
    </div>
  );
}
