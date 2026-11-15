import {
  type KeyboardEvent as ReactKeyboardEvent,
  type MutableRefObject,
  type PointerEvent as ReactPointerEvent,
  useCallback,
  useRef,
  useState,
} from 'react';
import { SPLIT_VIEW_DIVIDER_WIDTH, type SplitViewLayout } from './constants';

const ARROW_STEP = 1;
const LARGE_ARROW_STEP = 5;

interface SplitViewControlsOptions {
  readonly rootRef: MutableRefObject<HTMLDivElement | null>;
  readonly layout: SplitViewLayout;
  readonly chatOnRight: boolean;
  readonly effectiveSplit: number;
  readonly min: number;
  readonly max: number;
  readonly applySplit: (requested: number, announceChange: boolean) => void;
  readonly announce: (message: string) => void;
}

export interface SplitViewControls {
  readonly dragging: boolean;
  readonly handleKeyDown: (event: ReactKeyboardEvent<HTMLDivElement>) => void;
  readonly handlePointerDown: (event: ReactPointerEvent<HTMLDivElement>) => void;
  readonly handlePointerMove: (event: ReactPointerEvent<HTMLDivElement>) => void;
  readonly handlePointerUp: (event: ReactPointerEvent<HTMLDivElement>) => void;
  readonly handlePointerCancel: (event: ReactPointerEvent<HTMLDivElement>) => void;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

/** Keyboard and pointer seam behavior kept separate from the layout measurement. */
export function useSplitViewControls({
  rootRef,
  layout,
  chatOnRight,
  effectiveSplit,
  min,
  max,
  applySplit,
  announce,
}: SplitViewControlsOptions): SplitViewControls {
  const pointerIdRef = useRef<number | null>(null);
  const lastSplitRef = useRef(effectiveSplit);
  const [dragging, setDragging] = useState(false);
  lastSplitRef.current = effectiveSplit;

  const updateSplit = useCallback(
    (requested: number, announceChange: boolean) => {
      const next = clamp(requested, min, max);
      lastSplitRef.current = next;
      applySplit(next, announceChange);
    },
    [applySplit, max, min],
  );

  const handleKeyDown = useCallback(
    (event: ReactKeyboardEvent<HTMLDivElement>) => {
      let next: number | undefined;
      if (event.key === 'Home') next = min;
      else if (event.key === 'End') next = max;
      else {
        const step = event.shiftKey ? LARGE_ARROW_STEP : ARROW_STEP;
        const negative =
          layout === 'stacked'
            ? event.key === 'ArrowUp' || event.key === 'ArrowLeft'
            : event.key === 'ArrowLeft' || event.key === 'ArrowUp';
        const positive =
          layout === 'stacked'
            ? event.key === 'ArrowDown' || event.key === 'ArrowRight'
            : event.key === 'ArrowRight' || event.key === 'ArrowDown';
        const direction = negative ? -1 : positive ? 1 : 0;
        if (direction !== 0) next = effectiveSplit + direction * (chatOnRight ? -step : step);
      }
      if (next === undefined) return;

      event.preventDefault();
      updateSplit(next, true);
    },
    [chatOnRight, effectiveSplit, layout, max, min, updateSplit],
  );

  const updateFromPointer = useCallback(
    (clientX: number, clientY: number, announceChange: boolean) => {
      const root = rootRef.current;
      if (root === null) return;
      const rect = root.getBoundingClientRect();
      const stacked = layout === 'stacked';
      const total = (stacked ? rect.height : rect.width) - SPLIT_VIEW_DIVIDER_WIDTH;
      if (total <= 0) return;

      const position = stacked
        ? (chatOnRight ? rect.bottom - clientY : clientY - rect.top) - SPLIT_VIEW_DIVIDER_WIDTH / 2
        : (chatOnRight ? rect.right - clientX : clientX - rect.left) -
          SPLIT_VIEW_DIVIDER_WIDTH / 2;
      updateSplit((position / total) * 100, announceChange);
    },
    [chatOnRight, layout, rootRef, updateSplit],
  );

  const handlePointerDown = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>) => {
      if (event.button !== 0) return;
      event.preventDefault();
      pointerIdRef.current = event.pointerId;
      setDragging(true);
      event.currentTarget.setPointerCapture(event.pointerId);
      updateFromPointer(event.clientX, event.clientY, false);
    },
    [updateFromPointer],
  );

  const handlePointerMove = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>) => {
      if (pointerIdRef.current !== event.pointerId) return;
      updateFromPointer(event.clientX, event.clientY, false);
    },
    [updateFromPointer],
  );

  const releasePointer = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>) => {
      if (pointerIdRef.current !== event.pointerId) return false;
      pointerIdRef.current = null;
      setDragging(false);
      if (event.currentTarget.hasPointerCapture(event.pointerId)) {
        event.currentTarget.releasePointerCapture(event.pointerId);
      }
      return true;
    },
    [],
  );

  const handlePointerUp = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>) => {
      if (!releasePointer(event)) return;
      announce(`Chat pane ${Math.round(lastSplitRef.current)} percent.`);
    },
    [announce, releasePointer],
  );

  const handlePointerCancel = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>) => {
      releasePointer(event);
    },
    [releasePointer],
  );

  return {
    dragging,
    handleKeyDown,
    handlePointerDown,
    handlePointerMove,
    handlePointerUp,
    handlePointerCancel,
  };
}
