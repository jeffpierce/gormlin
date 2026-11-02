import { useCallback, useMemo, useState } from 'react';
import { pinKey } from './modelPickerOrder';
import { loadPickerPrefs, recordUse, savePickerPrefs, togglePin, type PickerPrefs } from './modelPickerPrefs';

/** Pins and recent use for the model picker; every change is written back to localStorage. */
export function useModelPickerPrefs() {
  const [prefs, setPrefs] = useState<PickerPrefs>(() => loadPickerPrefs());
  const update = useCallback((change: (current: PickerPrefs) => PickerPrefs) => {
    setPrefs((current) => { const next = change(current); savePickerPrefs(next); return next; });
  }, []);
  const pins = useMemo(() => new Set(prefs.pins), [prefs.pins]);
  const recents = useMemo(() => new Map(Object.entries(prefs.recents)), [prefs.recents]);
  return {
    pins, recents,
    pin: (accountId: string, modelId: string) => update((current) => togglePin(current, pinKey(accountId, modelId))),
    use: (accountId: string, modelId: string) => update((current) => recordUse(current, pinKey(accountId, modelId), Date.now())),
  };
}
