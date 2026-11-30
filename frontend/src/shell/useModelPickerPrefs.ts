import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { pinKey } from './modelPickerOrder';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { subscribePushedRead } from '../bridge/stateTopic';
import { EMPTY_PICKER_PREFS, fromWire, recordUse, toWire, togglePin, type PickerPrefs } from './modelPickerPrefs';

export interface ModelPickerPrefsController {
  readonly pins: ReadonlySet<string>;
  readonly recents: ReadonlyMap<string, number>;
  /** The last refusal of the person's own pin or recent change, in words; empty when the last write was saved. */
  readonly error: string;
  readonly pin: (accountId: string, modelId: string) => void;
  readonly use: (accountId: string, modelId: string) => void;
}

/**
 * Pins and recent use live in the host's settings, shared by every surface. A
 * change shows at once and is written as a typed model_picker patch; if the host
 * refuses or the write fails, the picker returns to what the host holds and
 * says so. Nothing is retried or kept in the page.
 */
export function useModelPickerPrefs(client: HostClient, ready: boolean): ModelPickerPrefsController {
  const [prefs, setPrefs] = useState<PickerPrefs>(EMPTY_PICKER_PREFS);
  const [error, setError] = useState('');
  const confirmed = useRef<{ prefs: PickerPrefs }>({ prefs: EMPTY_PICKER_PREFS });
  const queue = useRef<Promise<void>>(Promise.resolve());

  const read = useCallback(async () => {
    const view = await client.readConfig();
    const next = fromWire(view.model_picker ?? { pinned: [], recent: [] });
    confirmed.current = { prefs: next };
    setPrefs(next);
  }, [client]);

  // Reads once now and again on every pushed config revision (another window or the host changed the settings).
  // A failed read of the pins is the host's own: the menu lists models without them, and the cause goes to diagnostics.
  // The read runs behind any save of ours, so it never shows a half-saved pin list.
  useEffect(() => ready ? subscribePushedRead(client, 'config', () => {
    queue.current = queue.current.then(() => read()).then(() => setError(''), (cause: unknown) => reportActiveUIEvent({ level: 'warn', event: 'composer.model_prefs.read_failed', surface: 'chat',
      cause: cause instanceof Error && cause.message ? cause.message : 'unreadable' }));
    return queue.current;
  }) : undefined, [client, ready, read]);

  const update = useCallback((change: (current: PickerPrefs) => PickerPrefs) => {
    queue.current = queue.current.then(async () => {
      const next = change(confirmed.current.prefs);
      setPrefs(next);
      try {
        const receipt = await client.applyConfig({ patch: { model_picker: toWire(next) } });
        if (receipt.outcome !== 'applied' || receipt.resulting_revision === null) throw new Error(receipt.message || 'The host did not apply the change.');
        confirmed.current = { prefs: next };
        setError('');
      } catch (cause) {
        setError(`Pins and recent models were not saved: ${cause instanceof Error ? cause.message : 'host unavailable'}`);
        try { await read(); } catch { setPrefs(confirmed.current.prefs); }
      }
    });
  }, [client, read]);

  const pins = useMemo(() => new Set(prefs.pins), [prefs.pins]);
  const recents = useMemo(() => new Map(Object.entries(prefs.recents)), [prefs.recents]);
  const pin = useCallback((accountId: string, modelId: string) => update((current) => togglePin(current, pinKey(accountId, modelId))), [update]);
  const use = useCallback((accountId: string, modelId: string) => update((current) => recordUse(current, pinKey(accountId, modelId), Date.now())), [update]);
  return useMemo(() => ({ pins, recents, error, pin, use }), [pins, recents, error, pin, use]);
}
