import type { KeyboardEvent, Ref } from 'react';
import { MIN_CONTEXT_PRESETS, MODEL_PICKER_ORDER_RULE, type PickerFilters } from './modelPickerOrder';

/** Search box, filter chips and the hidden-by-filters count line at the top of the model menu. */
export function ModelPickerControls({ query, onQuery, filters, onFilters, hidden, searchRef, onSearchKeyDown }: {
  readonly query: string;
  readonly onQuery: (value: string) => void;
  readonly filters: PickerFilters;
  readonly onFilters: (next: PickerFilters) => void;
  readonly hidden: number;
  readonly searchRef: Ref<HTMLInputElement>;
  readonly onSearchKeyDown: (event: KeyboardEvent<HTMLInputElement>) => void;
}) {
  const toggle = (name: 'toolCalling' | 'reasoning' | 'vision', label: string, title: string) =>
    <button type="button" className="gormlinComposer__modelFilter target-size gormlin-focus-ring"
      aria-pressed={filters[name]} title={title} onClick={() => onFilters({ ...filters, [name]: !filters[name] })}>{label}</button>;
  return <div className="gormlinComposer__modelControls" title={MODEL_PICKER_ORDER_RULE}>
    <input ref={searchRef} type="search" className="gormlinComposer__modelSearch gormlin-focus-ring" value={query}
      aria-label="Search models by name or id" placeholder="Search models" autoComplete="off" spellCheck={false}
      onChange={(event) => onQuery(event.target.value)} onKeyDown={onSearchKeyDown} />
    <div className="gormlinComposer__modelFilters" role="group" aria-label="Model filters">
      {toggle('toolCalling', 'Tool calling', 'Models known not to support tool calling are shown disabled. Unknown support is not filtered.')}
      {toggle('reasoning', 'Reasoning', 'Hide models known not to reason. Unknown is not hidden.')}
      {toggle('vision', 'Vision', 'Hide models known not to accept images. Unknown is not hidden.')}
      <label className="gormlinComposer__modelMinContext">Min context{' '}
        <select value={filters.minContext} aria-label="Minimum context length" onChange={(event) => onFilters({ ...filters, minContext: Number(event.target.value) })}>
          {MIN_CONTEXT_PRESETS.map((preset) => <option key={preset.value} value={preset.value}>{preset.label}</option>)}
        </select>
      </label>
    </div>
    {hidden > 0 && <p className="gormlinComposer__modelEmpty gormlinComposer__modelHidden" role="status">{hidden} hidden by filters</p>}
  </div>;
}
