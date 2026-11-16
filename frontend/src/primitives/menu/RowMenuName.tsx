import type { ReactElement, ReactNode } from 'react';
import type { RowMenuController } from './useRowMenu';
import { FOCUS_RING_CLASS } from '../focus';
import './rowMenu.css';

/**
 * The name of a row that has no control of its own, made the row's menu button: a click, Enter or Space opens
 * the row's menu under it, and again closes it. The visible name stays as it was; the accessible name says what
 * the button opens.
 */
export function RowMenuName({ menu, label, children, className }: { readonly menu: RowMenuController; readonly label: string; readonly children: ReactNode; readonly className?: string }): ReactElement {
  return <button type="button" {...menu.triggerProps} aria-label={label} className={['rowMenu__name', FOCUS_RING_CLASS, className].filter(Boolean).join(' ')}
    onClick={(event) => { if (menu.isOpen) menu.close(); else menu.openFrom(event.currentTarget, event.detail === 0 ? 'keyboard' : 'pointer'); }}>{children}</button>;
}
