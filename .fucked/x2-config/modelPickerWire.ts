/**
 * The operator's model picker pins and recents as the host stores them (the
 * `model_picker` section of settings, internal/seam/model_picker_prefs.go).
 * Recent is newest first. The host bounds both lists and refuses a reference to
 * an account it does not know; this parser refuses anything malformed.
 */
export interface ModelPickerRefWire {
  readonly account_id: string;
  readonly model_id: string;
}
export interface ModelPickerPrefsWire {
  readonly pinned: readonly ModelPickerRefWire[];
  readonly recent: readonly ModelPickerRefWire[];
}

export const MAX_PINNED_MODELS = 100;
export const MAX_RECENT_MODELS = 20;

const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string' || value === '' || value.length > 256) throw new Error(`Malformed ${label}.`);
  return value;
};

function refs(value: unknown, label: string, max: number): ModelPickerRefWire[] {
  if (value === undefined || value === null) return [];
  if (!Array.isArray(value) || value.length > max) throw new Error(`Malformed ${label}.`);
  return value.map((item, index) => {
    if (item === null || typeof item !== 'object') throw new Error(`Malformed ${label}[${index}].`);
    const row = item as Record<string, unknown>;
    return { account_id: text(row.account_id, `${label}[${index}].account_id`), model_id: text(row.model_id, `${label}[${index}].model_id`) };
  });
}

export function parseModelPicker(value: unknown): ModelPickerPrefsWire {
  if (value === undefined || value === null) return { pinned: [], recent: [] };
  if (typeof value !== 'object' || Array.isArray(value)) throw new Error('Malformed config.model_picker.');
  const row = value as Record<string, unknown>;
  return { pinned: refs(row.pinned, 'config.model_picker.pinned', MAX_PINNED_MODELS), recent: refs(row.recent, 'config.model_picker.recent', MAX_RECENT_MODELS) };
}
