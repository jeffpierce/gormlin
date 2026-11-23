import type { KeyboardEvent, MutableRefObject } from 'react';
import type { ChatConversationTab } from './ChatTabStrip';
import { tabLabel, tabSlot, tabWidth } from '../primitives/tabs/utils';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import type { ChatTabState } from './backgroundTabSignals';
import { useBoardPaneContext } from './boardPaneContext';

/** A tab with no live or unseen state shows the idle (pending) glyph. */
const signalGlyph = (signal: ChatTabState) => stateFor(signal === 'working' ? 'running' : signal === 'waiting' ? 'holding' : signal === 'failed' ? 'failed' : 'completed');

/** Separate close button: interactive descendants of a tab button are invalid. */
export function ChatTabItems({ tabs, activeId, focusedId, refs, onActivate, onFocus, onClose, onKeyDown }: {
  tabs: readonly ChatConversationTab[]; activeId?: string; focusedId?: string;
  refs: MutableRefObject<Map<string, HTMLButtonElement>>;
  onActivate: (id: string) => void; onFocus: (id: string) => void;
  onClose: (id: string) => void;
  onKeyDown: (event: KeyboardEvent<HTMLButtonElement>, id: string) => void;
}) {
  // A tab dragged onto a Board pane shows its conversation there (useBoardPaneDrag); a press that does not move is a click.
  const boardPanes = useBoardPaneContext();
  return <div className="chat-tab-strip__items">
    {tabs.map((tab) => <div key={tab.id} className="chat-tab-strip__item" role="presentation" data-selected={tab.id === activeId} style={{ width: tabWidth(tab, activeId) }}>
      <button type="button" role="tab" className="chat-tab-strip__tab" data-tab-id={tab.id}
        ref={(element) => { if (element) refs.current.set(tab.id, element); else refs.current.delete(tab.id); }}
        aria-selected={tab.id === activeId} aria-label={tab.ariaLabel} aria-busy={tab.loading === true ? true : undefined} data-loading={tab.loading === true ? 'true' : undefined} disabled={tab.disabled}
        tabIndex={tab.id === focusedId && !tab.disabled ? 0 : -1}
        onFocus={() => onFocus(tab.id)} onClick={() => onActivate(tab.id)} onKeyDown={(event) => onKeyDown(event, tab.id)}
        onPointerDown={(event) => { if (!tab.disabled) boardPanes?.beginTabDrag(event, tab.id); }}>
        {tabSlot(tab)}<span className="chat-tab-strip__signal" data-signal={tab.signal ?? 'idle'} aria-hidden="true"><StatusIndicator state={tab.loading ? stateFor('running') : tab.signal ? signalGlyph(tab.signal) : stateFor('pending')} showWord={false} /></span>
        <span className="chat-tab-strip__label">{tabLabel(tab)}</span>
        {tab.muted ? <span className="chat-tab-strip__state" aria-label="Muted">Muted</span> : null}
        {tab.id !== activeId && !tab.muted && (tab.unread ?? 0) > 0 ? <span className="chat-tab-strip__badge" aria-label={`${tab.unread} unread`}>{tab.unread}</span> : null}
      </button>
      {tab.id === activeId ? <button type="button" className="chat-tab-strip__close" aria-label={`Close ${typeof tabLabel(tab) === 'string' ? tabLabel(tab) : 'conversation'} tab`} onClick={() => onClose(tab.id)}>
        <svg width="9" height="9" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M3 3l6 6M9 3l-6 6" /></svg>
      </button> : null}
    </div>)}
  </div>;
}
