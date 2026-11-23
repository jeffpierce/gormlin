import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
} from 'react';
import { useRovingTabIndex } from '../primitives/focus';
import { OverflowMenu } from '../primitives/tabs/OverflowMenu';
import { ChatTabItems } from './ChatTabItems';
import { ChatTabBoardMenuItems } from './ChatTabBoardMenuItems';
import '../primitives/target-size/target-size.css';
import type { ConversationTab, TabId } from '../primitives/tabs';
import {
  DEFAULT_VISIBLE_TAB_COUNT, ACTIVE_TAB_WIDTH, INACTIVE_TAB_WIDTH,
  getVisibleCount,
} from '../primitives/tabs/utils';
import './ChatTabStrip.css';
import type { ChatTabState } from './backgroundTabSignals';

export interface ChatConversationTab extends ConversationTab {
  unread?: number;
  muted?: boolean;
  /** The tab's state glyph (backgroundTabSignals.ts); absent when the tab is idle. */
  signal?: ChatTabState;
  /** The tab's conversation is being opened (it was dormant); it activates when the open finishes. */
  loading?: boolean;
}

export interface ChatTabStripProps {
  tabs: readonly ChatConversationTab[];
  activeTabId?: TabId;
  onActivate: (tabId: TabId) => void;
  onClose: (tabId: TabId) => void;
  onDuplicate: (tabId: TabId) => void;
  onMute: (tabId: TabId) => void;
  onRepository?: (tabId: TabId) => void;
  onNew: () => void;
}

type MenuAction = 'duplicate' | 'mute' | 'repository' | 'close';

export function ChatTabStrip({
  tabs: providedTabs,
  activeTabId,
  onActivate,
  onClose,
  onDuplicate,
  onMute,
  onRepository,
  onNew,
}: ChatTabStripProps): ReactElement {
  const tabs = providedTabs.map((tab) => ({ ...tab, width: tab.id === activeTabId ? ACTIVE_TAB_WIDTH : INACTIVE_TAB_WIDTH }));
  const rootRef = useRef<HTMLDivElement>(null);
  const tablistRef = useRef<HTMLDivElement>(null);
  const overflowButtonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const tabRefs = useRef(new Map<TabId, HTMLButtonElement>());
  const [visibleCount, setVisibleCount] = useState(() =>
    Math.min(DEFAULT_VISIBLE_TAB_COUNT, tabs.length),
  );
  const [overflowOpen, setOverflowOpen] = useState(false);
  const [menuTabId, setMenuTabId] = useState<TabId>();
  const [menuPosition, setMenuPosition] = useState({ left: 0, top: 40 });
  const enabledTabs = tabs.filter((tab) => !tab.disabled);
  const resolvedActiveId = enabledTabs.some((tab) => tab.id === activeTabId)
    ? activeTabId
    : enabledTabs[0]?.id;
  const activeIndex = tabs.findIndex((tab) => tab.id === resolvedActiveId);
  const visibleStart = Math.max(0, activeIndex - visibleCount + 1);
  const visibleTabs = tabs.slice(visibleStart, visibleStart + visibleCount);
  const hiddenTabs = tabs.filter((tab) => !visibleTabs.includes(tab));
  const selectedRef = useRef<string>();
  const roving = useRovingTabIndex<HTMLButtonElement>({
    itemCount: tabs.length,
    initialIndex: activeIndex >= 0 ? activeIndex : 0,
    orientation: 'horizontal',
    isItemDisabled: (index) => tabs[index]?.disabled === true,
  });
  const focusedTabId = tabs[roving.activeIndex]?.id ?? resolvedActiveId;
  const closeTab = (id: TabId) => {
    // Move focus before the close removes its trigger, including the last tab.
    const index = visibleTabs.findIndex((tab) => tab.id === id);
    const next = visibleTabs.slice(index + 1).find((tab) => !tab.disabled)
      ?? visibleTabs.slice(0, index).reverse().find((tab) => !tab.disabled);
    if (next) tabRefs.current.get(next.id)?.focus();
    else rootRef.current?.querySelector<HTMLButtonElement>('.chat-tab-strip__new')?.focus();
    onClose(id);
  };

  const measure = useCallback(() => {
    const width = Math.max(0, (tablistRef.current?.clientWidth ?? 0) - 76);
    // Reserve the overflow affordance before calculating the fitting tabs.
    const fit = getVisibleCount(tabs, width, resolvedActiveId);
    const hasOverflow = tabs.length > DEFAULT_VISIBLE_TAB_COUNT || fit < tabs.length;
    // Budget the wider selected tab even when it used to be in overflow.
    const measured = resolvedActiveId ? [tabs[activeIndex], ...tabs.filter((tab) => tab.id !== resolvedActiveId)] : tabs;
    const next = Math.min(DEFAULT_VISIBLE_TAB_COUNT, getVisibleCount(measured, hasOverflow ? Math.max(0, width - 54) : width, resolvedActiveId));
    setVisibleCount((current) => (current === next ? current : next));
  }, [activeIndex, resolvedActiveId, tabs]);

  useEffect(() => {
    measure();
    const element = tablistRef.current;
    if (element === null) return undefined;
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(measure);
      observer.observe(element);
      return () => observer.disconnect();
    }
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [measure]);

  useEffect(() => {
    if (selectedRef.current !== resolvedActiveId && activeIndex >= 0) {
      selectedRef.current = resolvedActiveId;
      roving.setActiveIndex(activeIndex);
    }
  }, [activeIndex, resolvedActiveId, roving.setActiveIndex]);

  useEffect(() => {
    if (menuTabId === undefined) return undefined;
    const close = (event: PointerEvent) => {
      if (rootRef.current !== null && event.target instanceof Node && !rootRef.current.contains(event.target)) {
        setMenuTabId(undefined);
      }
    };
    const escape = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        setMenuTabId(undefined);
        tabRefs.current.get(menuTabId)?.focus();
      }
    };
    document.addEventListener('pointerdown', close);
    document.addEventListener('keydown', escape);
    return () => {
      document.removeEventListener('pointerdown', close);
      document.removeEventListener('keydown', escape);
    };
  }, [menuTabId]);

  useEffect(() => {
    if (menuTabId !== undefined) {
      menuRef.current?.querySelector<HTMLButtonElement>('[role="menuitem"]')?.focus();
    }
  }, [menuTabId]);

  useEffect(() => {
    if (!overflowOpen) return;
    rootRef.current?.querySelector<HTMLButtonElement>('.tabs__overflow-menu [role="menuitem"]:not(:disabled)')?.focus();
    const dismiss = (event: PointerEvent) => {
      if (event.target instanceof Node && !rootRef.current?.contains(event.target)) setOverflowOpen(false);
    };
    const escape = (event: globalThis.KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault(); setOverflowOpen(false); overflowButtonRef.current?.focus();
    };
    document.addEventListener('pointerdown', dismiss);
    document.addEventListener('keydown', escape);
    return () => { document.removeEventListener('pointerdown', dismiss); document.removeEventListener('keydown', escape); };
  }, [overflowOpen]);

  const openMenu = (tabId: TabId, element?: HTMLElement) => {
    setOverflowOpen(false);
    const root = rootRef.current?.getBoundingClientRect();
    const tab = element?.getBoundingClientRect();
    setMenuPosition({
      left: Math.max(0, (tab?.left ?? root?.left ?? 0) - (root?.left ?? 0)),
      top: rootRef.current?.offsetHeight ?? 44,
    });
    setMenuTabId(tabId);
  };

  const activateMenuAction = (action: MenuAction) => {
    if (menuTabId === undefined) return;
    const tabId = menuTabId;
    setMenuTabId(undefined);
    tabRefs.current.get(tabId)?.focus();
    if (action === 'duplicate') onDuplicate(tabId);
    if (action === 'mute') onMute(tabId);
    if (action === 'repository') onRepository?.(tabId);
    if (action === 'close') closeTab(tabId);
  };

  const onTabKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>, tabId: TabId) => {
    const index = tabs.findIndex((tab) => tab.id === tabId);
    if (index < 0) return;
    if (event.key === 'Delete') {
      event.preventDefault();
      closeTab(tabId);
      return;
    }
    if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) {
      event.preventDefault();
      openMenu(tabId, event.currentTarget);
      return;
    }
    const itemProps = roving.getItemProps(index);
    itemProps.onKeyDown(event);
    if (!event.defaultPrevented) return;
    const enabled = tabs
      .map((tab, itemIndex) => (tab.disabled ? -1 : itemIndex))
      .filter((itemIndex) => itemIndex >= visibleStart && itemIndex < visibleStart + visibleCount);
    const current = enabled.indexOf(index);
    const destination = event.key === 'Home'
      ? enabled[0]
      : event.key === 'End'
        ? enabled[enabled.length - 1]
        : enabled[(current + (event.key === 'ArrowLeft' ? -1 : 1) + enabled.length) % enabled.length];
    if (destination !== undefined) tabRefs.current.get(tabs[destination]?.id ?? '')?.focus();
  };

  const menuKeys = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const items = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)'));
    if (!items.length) return;
    event.preventDefault();
    const index = items.indexOf(document.activeElement as HTMLButtonElement);
    items[event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 : (index + (event.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length]?.focus();
  };

  return (
    <div ref={rootRef} className="chat-tab-strip" onKeyDown={(event) => { if (overflowOpen && (event.target as HTMLElement).closest('[role="menu"]')) menuKeys(event); }}>
      <div ref={tablistRef} className="chat-tab-strip__bar" role="tablist" aria-label="Conversation tabs" onContextMenu={(event) => { const target = (event.target as HTMLElement).closest<HTMLButtonElement>('[role="tab"]'); const id = target?.dataset.tabId; if (target && id) { event.preventDefault(); openMenu(id, target); } }}>
        <ChatTabItems tabs={visibleTabs} activeId={resolvedActiveId} focusedId={visibleTabs.some((tab) => tab.id === focusedTabId) ? focusedTabId : resolvedActiveId} refs={tabRefs} onActivate={onActivate} onClose={closeTab} onFocus={(tabId) => { const index = tabs.findIndex((tab) => tab.id === tabId); if (index >= 0) roving.setActiveIndex(index); }} onKeyDown={onTabKeyDown} />
        {hiddenTabs.length > 0 ? <OverflowMenu hiddenTabs={hiddenTabs} activeTabId={resolvedActiveId} open={overflowOpen} buttonRef={overflowButtonRef} onToggle={() => { setMenuTabId(undefined); setOverflowOpen((open) => !open); }} onSelect={(tabId) => { onActivate(tabId); setOverflowOpen(false); requestAnimationFrame(() => tabRefs.current.get(tabId)?.focus()); }} /> : null}
        <button type="button" className="chat-tab-strip__new" aria-label="New conversation" onClick={onNew}><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.9" aria-hidden="true"><path d="M8 3.2v9.6M3.2 8h9.6" /></svg></button>
      </div>
      {menuTabId !== undefined ? <div ref={menuRef} className="chat-tab-strip__menu" role="menu" aria-label="Conversation tab actions" onKeyDown={menuKeys} style={{ left: menuPosition.left, top: menuPosition.top }}>
        <button type="button" role="menuitem" className="target-size" title="Opens a new, empty conversation with this tab's agent, model and workspace. Earlier messages are not copied."
          onClick={() => activateMenuAction('duplicate')}>Branch (empty, no history)</button>
        <button type="button" role="menuitem" className="target-size" onClick={() => activateMenuAction('mute')}>{tabs.find((tab) => tab.id === menuTabId)?.muted ? 'Unmute this stream' : 'Mute this stream'}</button>
        {onRepository && <button type="button" role="menuitem" className="target-size" onClick={() => activateMenuAction('repository')}>Repository…</button>}
        <ChatTabBoardMenuItems conversationId={menuTabId} onDone={() => { setMenuTabId(undefined); tabRefs.current.get(menuTabId)?.focus(); }} />
        <button type="button" role="menuitem" className="target-size chat-tab-strip__danger" onClick={() => activateMenuAction('close')}>Close tab</button>
      </div> : null}
    </div>
  );
}

export default ChatTabStrip;
