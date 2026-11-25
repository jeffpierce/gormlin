import { useEffect, useState } from 'react';
import { reportActiveUIEvent } from '../../diagnostic/uiEvent';
import { touchEnterNow } from './composerHints';

/**
 * Whether Enter inserts a newline (true: phone view on a touch screen, where a soft keyboard has no Shift and the Send
 * button sends) or sends (false: desktop, unchanged). Re-read when the primary pointer changes (a keyboard docked to a
 * tablet); every decision is logged once with what it was based on.
 */
export function useTouchEnter(): boolean {
  const [touch, setTouch] = useState(() => touchEnterNow().touch);
  useEffect(() => {
    const read = (reason: 'mount' | 'pointer_changed'): void => {
      const now = touchEnterNow();
      setTouch(now.touch);
      reportActiveUIEvent({ level: 'debug', event: 'composer.enter_mode', surface: 'shell',
        fields: { mode: now.touch ? 'newline' : 'send', browser_view: now.browserView, coarse_pointer: now.coarse, reason } });
    };
    read('mount');
    if (typeof matchMedia !== 'function') return undefined;
    const query = matchMedia('(pointer: coarse)');
    const onChange = (): void => read('pointer_changed');
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);
  return touch;
}
