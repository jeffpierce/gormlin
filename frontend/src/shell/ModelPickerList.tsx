import type { KeyboardEvent } from 'react';
import type { ComposerModelOption } from './useComposerModelOptions';
import type { RouteModelChoice } from './routeModelChoice';
import { ComposerModelChoiceRow } from './ComposerModelChoiceRow';
import { formatContext, formatPrice, pinKey, type PickerEntry, type PickerTier } from './modelPickerOrder';

export type PickerOption = ComposerModelOption;
const tierTitle: Readonly<Record<PickerTier, string>> = { auto: 'Automatic routing', pinned: 'Pinned', recent: 'Recently used', rest: '' };

/** Headings appear where the tier or (in the rest tier) the vendor changes. */
function headingFor(entry: PickerEntry<PickerOption>, previous: PickerEntry<PickerOption> | undefined): string | undefined {
  if (!previous || previous.tier !== entry.tier) return entry.tier === 'rest' ? entry.vendor : tierTitle[entry.tier];
  return entry.tier === 'rest' && previous.vendor.toLowerCase() !== entry.vendor.toLowerCase() ? entry.vendor : undefined;
}

export function ModelPickerList({ entries, selectedKey, pins, optionRefs, onNavigate, onSelect, onTogglePin }: {
  readonly entries: readonly PickerEntry<PickerOption>[];
  readonly selectedKey: string | undefined;
  readonly pins: ReadonlySet<string>;
  readonly optionRefs: { readonly current: Map<string, HTMLButtonElement> };
  readonly onNavigate: (event: KeyboardEvent<HTMLButtonElement>, option: ComposerModelOption) => void;
  readonly onSelect: (choice: RouteModelChoice, key: string) => void;
  readonly onTogglePin: (accountId: string, modelId: string) => void;
}) {
  const labelCount = new Map<string, Set<string>>();
  for (const { model } of entries) {
    const id = `${model.accountId}\u0000${model.label}`;
    labelCount.set(id, (labelCount.get(id) ?? new Set()).add(model.modelId));
  }
  return <div role="group" aria-label="Models">
    {entries.map((entry, index) => {
      const option = entry.model, heading = headingFor(entry, entries[index - 1]);
      const pinned = pins.has(pinKey(option.accountId, option.modelId));
      return <div key={option.key} className="gormlinComposer__modelEntry">
        {heading && <div className="gormlinComposer__modelGroup">{heading}</div>}
        <div className="gormlinComposer__modelEntryRow">
          <ComposerModelChoiceRow option={option} selected={option.key === selectedKey} extraReason={entry.disabledReason}
            facts={option.routeModel?.pool_id ? undefined : `${formatContext(option.inputTokenLimit)} · ${formatPrice(option.listedPrice)}`}
            duplicateDisplayLabel={(labelCount.get(`${option.accountId}\u0000${option.label}`)?.size ?? 0) > 1}
            optionRef={(node) => { if (node) optionRefs.current.set(option.key, node); else optionRefs.current.delete(option.key); }}
            onNavigate={onNavigate} onSelect={onSelect} />
          {/* Busy is aria-disabled, not disabled: a disabled button drops focus, and the menu closes on blur, hiding the progress. */}
          {option.rowAction && <button type="button" className="gormlinComposer__modelAction gormlin-focus-ring" aria-disabled={option.rowAction.busy === true}
            onClick={() => { if (!option.rowAction?.busy) option.rowAction?.run(); }}>{option.rowAction.label}</button>}
          {/* A pin names a provider account's model; route pools and status rows have none, so they offer no pin. */}
          {option.modelId && !option.routeModel?.pool_id && <button type="button" className="gormlinComposer__modelPin target-size gormlin-focus-ring" aria-pressed={pinned}
            aria-label={`${pinned ? 'Unpin' : 'Pin'} ${option.label}`} title={pinned ? 'Unpin' : 'Pin to the top'}
            onClick={() => onTogglePin(option.accountId, option.modelId)}>{pinned ? '★' : '☆'}</button>}
        </div>
      </div>;
    })}
  </div>;
}
