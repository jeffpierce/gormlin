import type { ModelPickerPrefs as ModelPickerPrefsWire } from '../bridge/generated/config.gen';

// Mirror internal/seam/model_picker_prefs.go; a type-only import keeps this module loadable by the node tests.
const MAX_PINNED_MODELS = 100;
const MAX_RECENT_MODELS = 20;

/**
 * Operator pins and recent use for the model picker. The host owns them (the
 * model_picker section of settings, shared by every surface); this module is
 * only the in-memory shape the picker orders from and the pure edits to it.
 * Pin keys come from pinKey() in modelPickerOrder: JSON [accountId, modelId].
 */
export interface PickerPrefs {
  readonly pins: readonly string[];
  /** Pin key -> recency score; higher is newer. */
  readonly recents: Readonly<Record<string, number>>;
}
export const EMPTY_PICKER_PREFS: PickerPrefs = { pins: [], recents: {} };

const key = (accountId: string, modelId: string): string => JSON.stringify([accountId, modelId]);

export function fromWire(wire: ModelPickerPrefsWire): PickerPrefs {
  const recents: Record<string, number> = {};
  wire.recent.forEach((ref, index) => { recents[key(ref.account_id, ref.model_id)] = wire.recent.length - index; });
  return { pins: wire.pinned.map((ref) => key(ref.account_id, ref.model_id)), recents };
}

export function toWire(prefs: PickerPrefs): ModelPickerPrefsWire {
  const ref = (pinKey: string) => { const [account_id, model_id] = JSON.parse(pinKey) as [string, string]; return { account_id, model_id }; };
  const recent = Object.entries(prefs.recents).sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).slice(0, MAX_RECENT_MODELS).map(([id]) => ref(id));
  return { pinned: prefs.pins.slice(0, MAX_PINNED_MODELS).map(ref), recent };
}

export function togglePin(prefs: PickerPrefs, id: string): PickerPrefs {
  return { ...prefs, pins: prefs.pins.includes(id) ? prefs.pins.filter((item) => item !== id) : [...prefs.pins, id] };
}

/** Records one use; the newest use scores highest and only the last 20 are kept. */
export function recordUse(prefs: PickerPrefs, id: string, now: number): PickerPrefs {
  const recents = { ...prefs.recents, [id]: now };
  const keep = Object.entries(recents).sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).slice(0, MAX_RECENT_MODELS);
  return { ...prefs, recents: Object.fromEntries(keep) };
}
