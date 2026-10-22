import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FocusEvent,
  type FocusEventHandler,
  type KeyboardEvent,
  type KeyboardEventHandler,
  type RefCallback,
} from 'react';

/** A composite widget chooses the orientation specified by its APG pattern. */
export type RovingOrientation = 'horizontal' | 'vertical' | 'both';

export interface UseRovingTabIndexOptions {
  /** Number of ordered items rendered in the composite widget. */
  itemCount: number;
  /** Item to make the group's single tab stop on first render. */
  initialIndex?: number;
  /** Which arrow keys move through the ordered items. Defaults to both. */
  orientation?: RovingOrientation;
  /** Whether an arrow at an edge continues at the opposite edge. */
  wrap?: boolean;
  /** Return true for items that must not receive roving focus. */
  isItemDisabled?: (index: number) => boolean;
}

export interface RovingItemProps<T extends HTMLElement = HTMLElement> {
  ref: RefCallback<T>;
  tabIndex: 0 | -1;
  onKeyDown: KeyboardEventHandler<T>;
  onFocus: FocusEventHandler<T>;
}

export interface RovingGroupProps<T extends HTMLElement = HTMLElement> {
  /** Restores the remembered item when the group itself is focused. */
  onFocus: FocusEventHandler<T>;
}

export interface UseRovingTabIndexResult<T extends HTMLElement = HTMLElement> {
  /** The remembered, enabled item; -1 means that the group has no item. */
  activeIndex: number;
  /** Props for an optional focusable group container. */
  getGroupProps: () => RovingGroupProps<T>;
  /** Props for each ordered item in the composite widget. */
  getItemProps: (index: number) => RovingItemProps<T>;
  /** Move the active item and focus it without scrolling the page. */
  focusItem: (index: number) => void;
  /** Return focus to the last active item in this group. */
  restoreFocus: () => void;
  /** Change the remembered item without moving DOM focus. */
  setActiveIndex: (index: number) => void;
}

function normalizeCount(value: number): number {
  return Number.isFinite(value) ? Math.max(0, Math.trunc(value)) : 0;
}

function clampIndex(index: number, itemCount: number): number {
  if (itemCount === 0) return -1;
  if (!Number.isFinite(index)) return 0;
  return Math.min(itemCount - 1, Math.max(0, Math.trunc(index)));
}

function findNextEnabled(
  currentIndex: number,
  direction: -1 | 1,
  itemCount: number,
  isItemDisabled: (index: number) => boolean,
  wrap: boolean,
): number {
  for (let step = 1; step <= itemCount; step += 1) {
    const rawIndex = currentIndex + direction * step;
    if (!wrap && (rawIndex < 0 || rawIndex >= itemCount)) return -1;
    const candidate = wrap
      ? ((rawIndex % itemCount) + itemCount) % itemCount
      : rawIndex;
    if (!isItemDisabled(candidate)) return candidate;
  }
  return -1;
}

function findBoundaryEnabled(
  fromStart: boolean,
  itemCount: number,
  isItemDisabled: (index: number) => boolean,
): number {
  for (let seen = 0; seen < itemCount; seen += 1) {
    const candidate = fromStart ? seen : itemCount - 1 - seen;
    if (!isItemDisabled(candidate)) return candidate;
  }
  return -1;
}

function resolveActiveIndex(
  preferredIndex: number,
  itemCount: number,
  isItemDisabled: (index: number) => boolean,
): number {
  const candidate = clampIndex(preferredIndex, itemCount);
  if (candidate < 0 || !isItemDisabled(candidate)) return candidate;
  return findNextEnabled(candidate, 1, itemCount, isItemDisabled, true);
}

function arrowDirection(
  key: string,
  orientation: RovingOrientation,
): -1 | 0 | 1 {
  const horizontal = orientation !== 'vertical';
  const vertical = orientation !== 'horizontal';
  if (horizontal && key === 'ArrowLeft') return -1;
  if (horizontal && key === 'ArrowRight') return 1;
  if (vertical && key === 'ArrowUp') return -1;
  if (vertical && key === 'ArrowDown') return 1;
  return 0;
}

/**
 * WAI-ARIA APG roving-tabindex behavior: one enabled item is tabbable,
 * arrows move within the group, and Home/End select its enabled boundaries.
 * State retains the last active item while a composite is removed and restored.
 * This supports the redesign's focus-zone rule: Tab stays in the active zone
 * and only the zone controller crosses boundaries. Source:
 * design/reference/gormlin-ui-redesign-2026-08-28/README.md:344-352.
 */
export function useRovingTabIndex<T extends HTMLElement = HTMLElement>(
  options: UseRovingTabIndexOptions,
): UseRovingTabIndexResult<T> {
  const itemCount = normalizeCount(options.itemCount);
  const orientation = options.orientation ?? 'both';
  const wrap = options.wrap ?? true;
  const isItemDisabled = useCallback(
    (index: number): boolean => options.isItemDisabled?.(index) ?? false,
    [options.isItemDisabled],
  );
  const [storedActiveIndex, setStoredActiveIndex] = useState(() =>
    resolveActiveIndex(options.initialIndex ?? 0, itemCount, isItemDisabled),
  );
  const activeIndex = resolveActiveIndex(
    storedActiveIndex,
    itemCount,
    isItemDisabled,
  );
  const itemRefs = useRef<Array<T | null>>([]);
  const itemRefCallbacks = useRef(new Map<number, RefCallback<T>>());
  const pendingFocusIndex = useRef<number | null>(null);

  useEffect(() => {
    if (storedActiveIndex !== activeIndex) {
      pendingFocusIndex.current = null;
      setStoredActiveIndex(activeIndex);
    }
  }, [activeIndex, storedActiveIndex]);

  const getItemRef = useCallback((index: number): RefCallback<T> => {
    const existing = itemRefCallbacks.current.get(index);
    if (existing !== undefined) return existing;
    const ref: RefCallback<T> = (element) => {
      itemRefs.current[index] = element;
    };
    itemRefCallbacks.current.set(index, ref);
    return ref;
  }, []);

  const focusElement = useCallback(
    (index: number): boolean => {
      const element = itemRefs.current[index];
      if (element === undefined || element === null || isItemDisabled(index)) {
        return false;
      }
      element.focus({ preventScroll: true });
      return true;
    },
    [isItemDisabled],
  );

  const setActiveIndex = useCallback(
    (index: number): void => {
      pendingFocusIndex.current = null;
      setStoredActiveIndex(resolveActiveIndex(index, itemCount, isItemDisabled));
    },
    [isItemDisabled, itemCount],
  );

  const focusItem = useCallback(
    (index: number): void => {
      const nextIndex = resolveActiveIndex(index, itemCount, isItemDisabled);
      setStoredActiveIndex(nextIndex);
      if (nextIndex < 0) {
        pendingFocusIndex.current = null;
        return;
      }
      pendingFocusIndex.current = focusElement(nextIndex) ? null : nextIndex;
    },
    [focusElement, isItemDisabled, itemCount],
  );

  const restoreFocus = useCallback((): void => {
    focusItem(activeIndex);
  }, [activeIndex, focusItem]);

  useEffect(() => {
    const pendingIndex = pendingFocusIndex.current;
    if (pendingIndex === null || pendingIndex !== activeIndex) return;
    if (focusElement(pendingIndex)) pendingFocusIndex.current = null;
  }, [activeIndex, focusElement, itemCount]);

  const handleItemFocus = useCallback(
    (index: number, event: FocusEvent<T>): void => {
      if (event.defaultPrevented || isItemDisabled(index)) return;
      pendingFocusIndex.current = null;
      setStoredActiveIndex(index);
    },
    [isItemDisabled],
  );

  const handleItemKeyDown = useCallback(
    (index: number, event: KeyboardEvent<T>): void => {
      if (
        event.defaultPrevented || event.altKey || event.ctrlKey ||
        event.metaKey || isItemDisabled(index)
      ) return;

      const direction = arrowDirection(event.key, orientation);
      let nextIndex = -1;
      if (direction !== 0) {
        nextIndex = findNextEnabled(
          index, direction, itemCount, isItemDisabled, wrap,
        );
      } else if (event.key === 'Home') {
        nextIndex = findBoundaryEnabled(true, itemCount, isItemDisabled);
      } else if (event.key === 'End') {
        nextIndex = findBoundaryEnabled(false, itemCount, isItemDisabled);
      } else {
        return;
      }

      event.preventDefault();
      if (nextIndex >= 0) focusItem(nextIndex);
    },
    [focusItem, isItemDisabled, itemCount, orientation, wrap],
  );

  const getItemProps = useCallback(
    (index: number): RovingItemProps<T> => {
      if (!Number.isInteger(index) || index < 0 || index >= itemCount) {
        throw new RangeError(
          `Roving item index ${index} is outside itemCount ${itemCount}.`,
        );
      }
      return {
        ref: getItemRef(index),
        tabIndex: index === activeIndex ? 0 : -1,
        onKeyDown: (event) => handleItemKeyDown(index, event),
        onFocus: (event) => handleItemFocus(index, event),
      };
    },
    [activeIndex, getItemRef, handleItemFocus, handleItemKeyDown, itemCount],
  );

  const handleGroupFocus = useCallback(
    (event: FocusEvent<T>): void => {
      if (event.defaultPrevented || event.target !== event.currentTarget) return;
      restoreFocus();
    },
    [restoreFocus],
  );

  const getGroupProps = useCallback(
    (): RovingGroupProps<T> => ({ onFocus: handleGroupFocus }),
    [handleGroupFocus],
  );

  return {
    activeIndex,
    focusItem,
    getGroupProps,
    getItemProps,
    restoreFocus,
    setActiveIndex,
  };
}
