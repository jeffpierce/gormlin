import { useSyncExternalStore, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { BoardPaneContext, type BoardPaneContextValue } from './boardPaneContext';
import type { BoardPaneDragStore } from './useBoardPaneDrag';
import './BoardPaneDragLayer.css';

/**
 * What a tab drag looks like: every pane that can take the tab is outlined
 * with a "Show here" label, the one under the pointer is filled, and the
 * tab's title follows the pointer. Pointer-only and hidden from assistive
 * technology; the tab menu is the way that works without a pointer.
 */
export function BoardPaneDragLayer({ store }: { readonly store: BoardPaneDragStore }) {
  const drag = useSyncExternalStore(store.subscribe, store.get, store.get);
  if (drag === null || typeof document === 'undefined') return null;
  return createPortal(<div className="boardPaneDragLayer" aria-hidden="true">
    {drag.targets.map(({ pane, rect }) => <div key={pane} className="boardPaneDragLayer__target" data-over={drag.over === pane}
      style={{ left: rect.left, top: rect.top, width: rect.width, height: rect.height }}><span>Show here</span></div>)}
    <div className="boardPaneDragLayer__ghost" style={{ transform: `translate(${Math.round(drag.point.x + 14)}px, ${Math.round(drag.point.y + 14)}px)` }}>{drag.title}</div>
  </div>, document.body);
}

/** Lends the Board's panes and the chat tab strip the shell's pane state, and draws the drag over the window. */
export function BoardPanesProvider({ value, store, children }: { readonly value: BoardPaneContextValue; readonly store: BoardPaneDragStore; readonly children: ReactNode }) {
  return <BoardPaneContext.Provider value={value}>{children}<BoardPaneDragLayer store={store} /></BoardPaneContext.Provider>;
}
