import { useEffect } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { UIEventInput } from '../bridge/uiEventClient';
import { MODEL_PICKER_ORDER_RULE, type PickerArrangement, type PickerEntry, type PickerFilters } from './modelPickerOrder';

/** Describe the exact arranged/page-sliced rows handed to ModelPickerList, not a second sorting model. */
export function pickerMenuEvent(choices: number, arranged: PickerArrangement, shown: readonly PickerEntry[],
  selectedKey: string | undefined, filters: PickerFilters, query: string): UIEventInput {
  const ids: string[] = [];
  for (const entry of shown) {
    if (ids.join(',').length + entry.model.key.length + 1 > 200) break;
    ids.push(entry.model.key);
  }
  return { level: 'debug', event: 'composer.model_picker_menu', surface: 'chat', fields: {
    choices, matched: arranged.entries.length, shown: shown.length,
    remaining: arranged.entries.length - shown.length, hidden_by_filters: arranged.hiddenByFilters,
    shown_keys: ids.join(','), shown_keys_omitted: shown.length - ids.length,
    selected_in: !selectedKey ? 'none' : shown.some((entry) => entry.model.key === selectedKey) ? 'shown'
      : arranged.entries.some((entry) => entry.model.key === selectedKey) ? 'later_page' : 'filtered_or_absent',
    sort_basis: MODEL_PICKER_ORDER_RULE, search_active: query.trim() !== '',
    filter_tools: filters.toolCalling, filter_reasoning: filters.reasoning, filter_vision: filters.vision,
    filter_min_context: filters.minContext,
    pinned_shown: shown.filter((entry) => entry.tier === 'pinned').length,
    recent_shown: shown.filter((entry) => entry.tier === 'recent').length,
  } };
}

export function usePickerMenuDiagnostics(open: boolean, choices: number, arranged: PickerArrangement,
  shown: readonly PickerEntry[], selectedKey: string | undefined, filters: PickerFilters, query: string): void {
  useEffect(() => {
    if (open) reportActiveUIEvent(pickerMenuEvent(choices, arranged, shown, selectedKey, filters, query));
  }, [open, choices, arranged, shown, selectedKey, filters, query]);
}
