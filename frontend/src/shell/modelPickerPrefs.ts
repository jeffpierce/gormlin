/** Pin keys come from pinKey() in modelPickerOrder. Operator pins and recent use for the model picker, kept in the shell's localStorage. */
const KEY = 'gormlin.shell.modelPicker.v1';
const MAX_RECENTS = 50;

export interface PickerPrefs {
  readonly pins: readonly string[];
  /** Pin key -> last-use time (ms since epoch). */
  readonly recents: Readonly<Record<string, number>>;
}
export interface PrefsStorage { getItem(key: string): string | null; setItem(key: string, value: string): void }
export const EMPTY_PICKER_PREFS: PickerPrefs = { pins: [], recents: {} };

export function parsePickerPrefs(raw: string | null): PickerPrefs {
  if (!raw) return EMPTY_PICKER_PREFS;
  try {
    const value = JSON.parse(raw) as { pins?: unknown; recents?: unknown };
    const pins = Array.isArray(value.pins) ? value.pins.filter((item): item is string => typeof item === 'string') : [];
    const recents: Record<string, number> = {};
    if (value.recents && typeof value.recents === 'object' && !Array.isArray(value.recents)) {
      for (const [id, at] of Object.entries(value.recents)) if (typeof at === 'number' && Number.isFinite(at)) recents[id] = at;
    }
    return { pins, recents };
  } catch { return EMPTY_PICKER_PREFS; }
}

function defaultStorage(): PrefsStorage | undefined {
  try { return typeof window === 'undefined' ? undefined : window.localStorage; } catch { return undefined; }
}

export function loadPickerPrefs(storage: PrefsStorage | undefined = defaultStorage()): PickerPrefs {
  try { return parsePickerPrefs(storage?.getItem(KEY) ?? null); } catch { return EMPTY_PICKER_PREFS; }
}

export function savePickerPrefs(prefs: PickerPrefs, storage: PrefsStorage | undefined = defaultStorage()): void {
  try { storage?.setItem(KEY, JSON.stringify(prefs)); } catch { /* storage can be disabled; prefs last this session */ }
}

export function togglePin(prefs: PickerPrefs, id: string): PickerPrefs {
  return { ...prefs, pins: prefs.pins.includes(id) ? prefs.pins.filter((item) => item !== id) : [...prefs.pins, id] };
}

export function recordUse(prefs: PickerPrefs, id: string, now: number): PickerPrefs {
  const recents = { ...prefs.recents, [id]: now };
  const keep = Object.entries(recents).sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).slice(0, MAX_RECENTS);
  return { ...prefs, recents: Object.fromEntries(keep) };
}
