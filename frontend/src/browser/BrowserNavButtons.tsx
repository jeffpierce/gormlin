import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import { ArrowIcon, CloseIcon, HomeIcon, ReloadIcon } from './browserChromeIcons';

export interface BrowserNavButtonsProps {
  readonly state: BrowserViewState; readonly answerSelected: boolean; readonly disabled: boolean; readonly busy: boolean;
  readonly busyActions: ReadonlySet<BrowserControlAction>; readonly nativeLoading: boolean;
  readonly lifecycle: BrowserControlAction;
  readonly onNavigate: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

/**
 * Back, forward, reload or stop, and home. Back on an answer returns to the page it was asked about without moving
 * that page's history, so it stays available while an agent holds the page or a navigation is in flight.
 */
export function BrowserNavButtons({ state, answerSelected, disabled, busy, busyActions, nativeLoading, lifecycle, onNavigate }: BrowserNavButtonsProps) {
  const button = 'browser-chrome__icon-button target-size';
  return (
    <div className="browser-chrome__nav-buttons">
      <button type="button" className={button} aria-label={answerSelected ? 'Back to page' : 'Back'} disabled={!answerSelected && (disabled || !state.can_go_back || busy)} onClick={() => onNavigate('back')}>
        <span className="browser-chrome__nav-visual"><ArrowIcon direction="back" /></span>
      </button>
      <button type="button" className={button} aria-label="Forward" disabled={disabled || !state.can_go_forward || busy} onClick={() => onNavigate('forward')}>
        <span className="browser-chrome__nav-visual"><ArrowIcon direction="forward" /></span>
      </button>
      <button type="button" className={button} aria-label={nativeLoading ? 'Stop loading' : 'Reload'}
        disabled={!nativeLoading && (disabled || busyActions.has(lifecycle) || state.url === undefined)} onClick={() => onNavigate(lifecycle)}>
        <span className={nativeLoading ? 'browser-chrome__nav-visual browser-chrome__nav-visual--stop' : 'browser-chrome__nav-visual'}>{nativeLoading ? <CloseIcon /> : <ReloadIcon />}</span>
      </button>
      <button type="button" className={button} aria-label="Home" disabled={disabled || busy} onClick={() => onNavigate('home')}>
        <span className="browser-chrome__nav-visual"><HomeIcon /></span>
      </button>
    </div>
  );
}
