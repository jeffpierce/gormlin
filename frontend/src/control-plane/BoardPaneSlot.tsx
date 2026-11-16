import { useEffect, useRef, type ReactNode } from 'react';
import { useBoardPaneContext } from '../shell/boardPaneContext';
import type { BoardPaneId } from '../shell/boardPanePlacement';
import './BoardPaneSlot.css';

const FOCUSABLE = '[tabindex], button:not(:disabled), a[href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled)';

/**
 * One Board pane's content, or the open conversation the operator put in the
 * pane. The pane's own content stays mounted, hidden, so giving the pane back
 * returns it exactly as it was left. Outside the shell (fixtures, tests) there
 * is no pane state and the content renders as it is.
 */
export function BoardPaneSlot({ pane, children }: { readonly pane: BoardPaneId; readonly children: ReactNode }) {
  const panes = useBoardPaneContext();
  const slot = useRef<HTMLDivElement>(null);
  const own = useRef<HTMLDivElement>(null);
  const register = panes?.register;
  useEffect(() => (register !== undefined && slot.current !== null ? register(pane, slot.current) : undefined), [register, pane]);
  if (panes === null) return <>{children}</>;
  const shown = panes.enabled ? panes.placements[pane] : undefined;
  const giveBack = (): void => {
    panes.giveBack(pane, 'header');
    // The header control leaves with the conversation; focus lands on the content that came back.
    requestAnimationFrame(() => own.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus());
  };
  return <div ref={slot} className="boardPaneSlot" data-board-pane={pane} data-showing={shown === undefined ? undefined : ''}>
    <div ref={own} className="boardPaneSlot__own" hidden={shown !== undefined}>{children}</div>
    {shown !== undefined && panes.renderConversation(shown, giveBack)}
  </div>;
}

export default BoardPaneSlot;
