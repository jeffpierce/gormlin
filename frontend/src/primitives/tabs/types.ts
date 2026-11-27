import type { CSSProperties, ReactNode } from 'react';

export type TabId = string;

/**
 * The tab strip does not classify state. `slot` is consumer-owned UI for
 * unread, draft, streaming, or another state without a primitive vocabulary.
 */
export interface TabItem {
  id: TabId;
  title?: ReactNode;
  label?: ReactNode;
  ariaLabel?: string;
  slot?: ReactNode;
  stateSlot?: ReactNode;
  icon?: ReactNode;
  /** Optional source-specific width; conversation defaults remain unchanged. */
  width?: number;
  pinned?: boolean;
  /** Optional visual tone, rendered as data-tone on strip and overflow items. */
  tone?: 'secure' | 'private';
  onClose?: () => void;
  /** Right-click or the context-menu key on the tab; the consumer owns the menu. */
  onContextMenu?: (anchor: { readonly x: number; readonly y: number }) => void;
  panel?: ReactNode;
  disabled?: boolean;
}

export type TabsActivationMode = 'automatic' | 'manual';

export interface TabsProps {
  tabs: readonly TabItem[];
  activeTabId?: TabId;
  defaultActiveTabId?: TabId;
  onActiveTabChange?: (tabId: TabId) => void;
  /** When set, tabs can be dragged (or moved with Ctrl+Shift+Arrow) to a new position in `tabs`. */
  onReorder?: (tabId: TabId, toIndex: number) => void;
  activationMode?: TabsActivationMode;
  nativePageOverlay?: boolean;
  ariaLabel?: string;
  renderPanel?: (tab: TabItem) => ReactNode;
  children?: ReactNode;
  className?: string;
  style?: CSSProperties;
}

export type ConversationTab = TabItem;
