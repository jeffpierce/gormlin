import { useEffect, useState } from 'react';
import type { Dispatch, SetStateAction } from 'react';
import type { ConversationTab, TabId } from '../primitives/tabs/types';
import { readShellLayout, saveShellLayout } from './shellLayoutPreferences';

export type StageTab = 'board' | 'browser' | 'jobs' | 'admin' | 'teams' | 'help';
export type StageLayout = 'single' | 'stacked' | 'side';
export type PanePosition = 'left' | 'right';
export type Density = 'aaa' | 'compact';

/**
 * The non-dynamic basis used before a host or a resizer supplies a value.
 * Keep this literal in one place so the chat pane cannot collapse to zero.
 */
export const STATIC_CHAT_SPLIT = 40;
const MIN_CHAT_SPLIT = 28;
const MAX_CHAT_SPLIT = 60;

export interface ShellState {
  stageTab: StageTab;
  stageLayout: StageLayout;
  panePosition: PanePosition;
  chatSplit: number;
  /** Explicit saved choice; null uses the AAA default at every window width. */
  densityOverride: Density | null;
  readonly density: Density;
  chatTabs: ConversationTab[];
  mutedChatTabs: ReadonlySet<TabId>;
  usageModalOpen: boolean;
}

export interface ShellStateActions {
  setStageTab: Dispatch<SetStateAction<StageTab>>;
  setStageLayout: Dispatch<SetStateAction<StageLayout>>;
  setPanePosition: Dispatch<SetStateAction<PanePosition>>;
  setChatSplit: (value: number) => void;
  setDensityOverride: Dispatch<SetStateAction<Density | null>>;
  setChatTabs: Dispatch<SetStateAction<ConversationTab[]>>;
  setMutedChatTabs: Dispatch<SetStateAction<ReadonlySet<TabId>>>;
  setUsageModalOpen: Dispatch<SetStateAction<boolean>>;
}

export type UseShellStateResult = ShellState & ShellStateActions;

function boundedChatSplit(value: number): number {
  if (!Number.isFinite(value)) return STATIC_CHAT_SPLIT;
  return Math.min(MAX_CHAT_SPLIT, Math.max(MIN_CHAT_SPLIT, value));
}

/** Owns local shell presentation state; it deliberately makes no host calls. */
export function useShellState(): UseShellStateResult {
  const [initialLayout] = useState(readShellLayout);
  const [stageTab, setStageTab] = useState<StageTab>(initialLayout.stageTab);
  const [stageLayout, setStageLayout] = useState<StageLayout>(initialLayout.stageLayout);
  const [panePosition, setPanePosition] = useState<PanePosition>(initialLayout.panePosition);
  const [chatSplit, setChatSplitState] = useState<number>(boundedChatSplit(initialLayout.chatSplit));
  const [densityOverride, setDensityOverride] = useState<Density | null>(initialLayout.densityOverride);
  const [chatTabs, setChatTabs] = useState<ConversationTab[]>([]);
  const [mutedChatTabs, setMutedChatTabs] = useState<ReadonlySet<TabId>>(new Set());
  const [usageModalOpen, setUsageModalOpen] = useState<boolean>(false);

  const setChatSplit = (value: number): void => {
    setChatSplitState(boundedChatSplit(value));
  };

  useEffect(() => {
    const current = readShellLayout();
    saveShellLayout({ ...current, stageTab, stageLayout, panePosition, chatSplit, densityOverride });
  }, [stageTab, stageLayout, panePosition, chatSplit, densityOverride]);

  return {
    stageTab,
    stageLayout,
    panePosition,
    chatSplit,
    densityOverride,
    density: densityOverride ?? 'aaa',
    chatTabs,
    mutedChatTabs,
    usageModalOpen,
    setStageTab,
    setStageLayout,
    setPanePosition,
    setChatSplit,
    setDensityOverride,
    setChatTabs,
    setMutedChatTabs,
    setUsageModalOpen,
  };
}
