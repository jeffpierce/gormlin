import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { KeyboardEvent as ReactKeyboardEvent, ReactElement } from 'react';
import './tabs.css';
import { OverflowMenu } from './OverflowMenu';
import { TabStrip } from './TabStrip';
import type { TabId, TabItem, TabsProps } from './types';
import { domSafePart, firstEnabledTab, getVisibleTabs, joinClassNames } from './utils';

const OVERFLOW_CONTROL_WIDTH = 66;

/** C2 widths plus APG roving focus; manual Enter activates the focused tab. */
export function Tabs({
  tabs,
  activeTabId,
  defaultActiveTabId,
  onActiveTabChange,
  onReorder,
  activationMode = 'automatic',
  nativePageOverlay = false,
  ariaLabel = 'Conversation tabs',
  renderPanel,
  children,
  className,
  style,
}: TabsProps): ReactElement {
  const rootRef = useRef<HTMLDivElement>(null), barRef = useRef<HTMLDivElement>(null), tablistRef = useRef<HTMLDivElement>(null);
  const overflowButtonRef = useRef<HTMLButtonElement>(null), tabRefs = useRef(new Map<TabId, HTMLButtonElement>());
  const focusAfterRender = useRef<TabId | undefined>(undefined), pendingActivation = useRef<TabId | undefined>(undefined);
  const previousActiveTabId = useRef<TabId | undefined>(undefined);
  const generatedId = useId();
  const idPrefix = `gormlin-tabs-${domSafePart(generatedId)}`;
  const enabledTabs = tabs.filter((tab) => !tab.disabled);
  const firstEnabledId = firstEnabledTab(tabs)?.id;
  const [uncontrolledActiveTabId, setUncontrolledActiveTabId] = useState<
    TabId | undefined
  >(() => {
    const requested = defaultActiveTabId ?? firstEnabledId;
    return enabledTabs.some((tab) => tab.id === requested)
      ? requested
      : firstEnabledId;
  });
  const [focusedTabId, setFocusedTabId] = useState<TabId | undefined>(
    () => activeTabId ?? uncontrolledActiveTabId ?? firstEnabledId,
  );
  const [layout, setLayout] = useState({ width: 0, gap: 0, overflowWidth: OVERFLOW_CONTROL_WIDTH });
  const [overflowOpen, setOverflowOpen] = useState(false);

  const isControlled = activeTabId !== undefined;
  const requestedActiveTabId = activeTabId ?? uncontrolledActiveTabId;
  const resolvedActiveTabId =
    enabledTabs.find((tab) => tab.id === requestedActiveTabId)?.id ??
    firstEnabledId;

  const measureOverflow = useCallback(() => {
    const tablist = tablistRef.current;
    const wholeWidth = barRef.current?.clientWidth ?? tablist?.clientWidth ?? 0;
    const viewport = tablist?.querySelector<HTMLElement>('.tabs__viewport');
    const gap = viewport ? Number.parseFloat(getComputedStyle(viewport).columnGap) || 0 : 0;
    const overflowWidth = overflowButtonRef.current?.offsetWidth ?? OVERFLOW_CONTROL_WIDTH;
    setLayout((current) => current.width === wholeWidth && current.gap === gap && current.overflowWidth === overflowWidth ? current : { width: wholeWidth, gap, overflowWidth });
  }, [resolvedActiveTabId, tabs]);

  useEffect(() => {
    measureOverflow();
    const tablist = tablistRef.current;
    if (tablist === null) return undefined;

    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(measureOverflow);
      observer.observe(tablist);
      return () => observer.disconnect();
    }

    if (typeof window === 'undefined') return undefined;
    window.addEventListener('resize', measureOverflow);
    return () => window.removeEventListener('resize', measureOverflow);
  }, [measureOverflow]);

  useEffect(() => {
    const enabledIds = new Set(enabledTabs.map((tab) => tab.id));
    const activeChanged = previousActiveTabId.current !== resolvedActiveTabId;
    if (activeChanged || focusedTabId === undefined || !enabledIds.has(focusedTabId)) setFocusedTabId(resolvedActiveTabId);
    if (pendingActivation.current === resolvedActiveTabId) pendingActivation.current = undefined;
    previousActiveTabId.current = resolvedActiveTabId;
  }, [enabledTabs, focusedTabId, resolvedActiveTabId]);

  useEffect(() => {
    if (!overflowOpen) return undefined;

    const closeOnOutsidePointer = (event: PointerEvent) => {
      if (
        rootRef.current !== null &&
        event.target instanceof Node &&
        !rootRef.current.contains(event.target)
      ) {
        setOverflowOpen(false);
      }
    };
    const closeOnEscape = (event: globalThis.KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      setOverflowOpen(false);
      overflowButtonRef.current?.focus();
    };

    document.addEventListener('pointerdown', closeOnOutsidePointer);
    document.addEventListener('keydown', closeOnEscape);
    return () => {
      document.removeEventListener('pointerdown', closeOnOutsidePointer);
      document.removeEventListener('keydown', closeOnEscape);
    };
  }, [overflowOpen]);

  const activateTab = useCallback(
    (tabId: TabId) => {
      if (!enabledTabs.some((tab) => tab.id === tabId)) return;
      if (tabId !== resolvedActiveTabId) pendingActivation.current = tabId;
      setFocusedTabId(tabId);
      if (!isControlled) setUncontrolledActiveTabId(tabId);
      if (tabId !== resolvedActiveTabId) onActiveTabChange?.(tabId);
    },
    [enabledTabs, isControlled, onActiveTabChange, resolvedActiveTabId],
  );

  const focusTab = useCallback((tabId: TabId) => {
    setFocusedTabId(tabId);
    const tabElement = tabRefs.current.get(tabId);
    if (tabElement === undefined) focusAfterRender.current = tabId;
    else tabElement.focus();
    if (typeof tabElement?.scrollIntoView === 'function') tabElement.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, []);

  const moveFocus = useCallback(
    (
      currentTabId: TabId,
      direction: 'next' | 'previous' | 'first' | 'last',
    ) => {
      if (enabledTabs.length === 0) return;
      const currentIndex = Math.max(
        0,
        enabledTabs.findIndex((tab) => tab.id === currentTabId),
      );
      const nextIndex =
        direction === 'first'
          ? 0
          : direction === 'last'
            ? enabledTabs.length - 1
            : direction === 'next'
              ? (currentIndex + 1) % enabledTabs.length
              : (currentIndex - 1 + enabledTabs.length) % enabledTabs.length;
      const nextTab = enabledTabs[nextIndex];
      if (nextTab === undefined) return;
      focusTab(nextTab.id);
      if (activationMode === 'automatic') activateTab(nextTab.id);
    },
    [activationMode, activateTab, enabledTabs, focusTab],
  );

  const onTabKeyDown = (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    tabId: TabId,
  ) => {
    if (onReorder !== undefined && event.ctrlKey && event.shiftKey) {
      const step = event.key === 'ArrowLeft' || event.key === 'PageUp' ? -1 : event.key === 'ArrowRight' || event.key === 'PageDown' ? 1 : 0;
      const at = tabs.findIndex((tab) => tab.id === tabId);
      if (step !== 0 && at >= 0) {
        event.preventDefault();
        if (at + step >= 0 && at + step < tabs.length) { focusAfterRender.current = tabId; onReorder(tabId, at + step); }
        return;
      }
    }
    const closing = event.key === 'Delete' ? enabledTabs.find((tab) => tab.id === tabId && tab.onClose) : undefined;
    if (closing) { event.preventDefault(); closing.onClose?.(); const next = enabledTabs.find((tab) => tab.id !== tabId); if (next) focusTab(next.id); return; }
    const moves: Record<string, 'next' | 'previous' | 'first' | 'last'> = {
      ArrowRight: 'next',
      ArrowLeft: 'previous',
      Home: 'first',
      End: 'last',
    };
    const direction = moves[event.key];
    if (direction !== undefined) {
      event.preventDefault();
      moveFocus(tabId, direction);
      return;
    }
    if (event.key === 'Enter') {
      event.preventDefault();
      activateTab(tabId);
    }
  };

  const visibleTabs = getVisibleTabs(
    tabs,
    layout.width || barRef.current?.clientWidth || 0,
    resolvedActiveTabId,
    focusedTabId,
    layout.gap,
    layout.overflowWidth,
    activationMode === 'manual' && pendingActivation.current === undefined,
  );
  const visibleTabIds = new Set(visibleTabs.map((tab) => tab.id));
  const hiddenTabs = tabs.filter((tab) => !visibleTabIds.has(tab.id));
  const overflowSelect = (tabId: TabId) => {
    focusAfterRender.current = tabId;
    activateTab(tabId);
    setOverflowOpen(false);
  };

  useEffect(() => {
    const tabId = focusAfterRender.current;
    if (tabId === undefined) return;
    if (!visibleTabIds.has(tabId)) {
      if (isControlled && pendingActivation.current === tabId && resolvedActiveTabId !== tabId) {
        focusAfterRender.current = undefined;
        pendingActivation.current = undefined;
      }
      return;
    }
    focusAfterRender.current = undefined;
    pendingActivation.current = undefined;
    tabRefs.current.get(tabId)?.focus();
  }, [isControlled, resolvedActiveTabId, visibleTabIds, visibleTabs]);

  return (
    <div
      ref={rootRef}
      data-browser-overlay={nativePageOverlay && overflowOpen ? 'tab-overflow' : undefined}
      className={joinClassNames('tabs', className)}
      style={style}
    >
      <div ref={barRef} className="tabs__bar">
        <div
          ref={tablistRef}
          className="tabs__tablist"
          role="tablist"
          aria-label={ariaLabel}
          aria-orientation="horizontal"
        >
          <TabStrip
            tabs={visibleTabs}
            idPrefix={idPrefix}
            activeTabId={resolvedActiveTabId}
            focusedTabId={focusedTabId}
            tabRefs={tabRefs}
            onActivate={activateTab}
            onFocus={setFocusedTabId}
            onKeyDown={onTabKeyDown}
            onDropTab={onReorder === undefined ? undefined : (dragId, targetId) => { const to = tabs.findIndex((tab) => tab.id === targetId); if (to >= 0 && dragId !== targetId) onReorder(dragId, to); }}
          />
        </div>
        {hiddenTabs.length > 0 ? (
          <OverflowMenu
            hiddenTabs={hiddenTabs}
            activeTabId={resolvedActiveTabId}
            open={overflowOpen}
            nativePageOverlay={nativePageOverlay}
            buttonRef={overflowButtonRef}
            onToggle={() => setOverflowOpen((open) => !open)}
            onSelect={overflowSelect}
          />
        ) : null}
      </div>

      <div className="tabs__panels">
        {tabs.map((tab) => {
          const tabDomId = `${idPrefix}-tab-${tab.id}`;
          const panelDomId = `${idPrefix}-panel-${tab.id}`;
          const content =
            tab.panel !== undefined
              ? tab.panel
              : renderPanel !== undefined
                ? renderPanel(tab)
                : tab.id === resolvedActiveTabId
                  ? children
                  : null;

          return (
            <div
              key={tab.id}
              id={panelDomId}
              className="tabs__panel"
              role="tabpanel"
              aria-labelledby={tabDomId}
              tabIndex={0}
              hidden={tab.id !== resolvedActiveTabId}
            >
              {content}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** Alias used by the design-system packet and later workspace surfaces. */
export const TabBar = Tabs;
export type {
  ConversationTab,
  TabId,
  TabItem,
  TabsActivationMode,
  TabsProps,
} from './types';
