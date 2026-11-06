import { ChipChevron } from './ChipChevron';
import type { ComposerBinding } from './composerTypes';
import type { ComposerModelOption } from './useComposerModelOptions';
import { sameRouteModelSelection, type RouteModelChoice } from './routeModelChoice';
import './ComposerBindingDetails.css';
import './ComposerModelChoice.css';
import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';
import { effortLevelLabel, type EffortChoice } from '../bridge/modelCapabilities';
import { ModelPickerList } from './ModelPickerList';
import { ModelPickerControls } from './ModelPickerControls';
import { arrangeModels, DEFAULT_PICKER_FILTERS, isAutoPickerKey, type PickerFilters } from './modelPickerOrder';
import type { ModelPickerPrefsController } from './useModelPickerPrefs';

/** No host connected: nothing is pinned or recent and nothing can be saved. */
const NO_PICKER_PREFS: ModelPickerPrefsController = { pins: new Set(), recents: new Map(), error: '', pin: () => undefined, use: () => undefined };
import { ComposerModelMenuFocus } from './composerModelMenuFocus';
import { NO_EFFORT_VALUE, type ComposerChipState } from './composerChipState';
import type { PermissionTier } from '../bridge/permissionTierProjection';

/** Composer.tsx's chip row: Model, Effort and Access. Split out to keep Composer.tsx under the file-size line. */

export interface ComposerChip { readonly label: string; readonly elevated?: boolean; }

function hasChipValue(label: string): boolean {
  const trimmed = label.trim();
  return trimmed !== '' && trimmed !== '—';
}

/** Rows rendered per page of the picker; larger catalogs grow by this on Show more. */
const MODEL_PAGE = 80;
const effortLabel = (option: EffortChoice): string => option.label ?? effortLevelLabel(option.value);
/** Short chip words for a saved model the current route listing does not confirm. */
function inventoryMark(status: ComposerModelOption['inventoryStatus'] | 'unchecked'): string | undefined {
  switch (status) {
    case 'reading': return 'checking model list';
    case 'absent': return 'not in current model list';
    case 'unavailable': return 'model list unavailable';
    case 'unchecked': return 'model list not read';
    default: return undefined;
  }
}

/** Read-only status chip (currently only the Model fallback when no bindings are published). */
export function ComposerChipView({
  name,
  label,
  elevated = false,
  showActivity = false,
}: ComposerChip & { readonly name: string; readonly showActivity?: boolean }) {
  const hasValue = hasChipValue(label);
  const displayLabel = hasValue ? label.trim() : '—';
  const className = [
    'gormlinComposer__chip',
    `gormlinComposer__chip--${name.toLowerCase()}`,
    elevated ? 'gormlinComposer__chip--elevated' : undefined,
    hasValue ? undefined : 'gormlinComposer__chip--empty',
  ].filter(Boolean).join(' ');

  return (
    <span className={className} role="status" aria-label={hasValue ? `${name}: ${displayLabel}` : `${name} unavailable`}>
      {showActivity && hasValue ? <span className="gormlinComposer__chipDot" aria-hidden="true" /> : null}
      <span className="gormlinComposer__chipLabel" aria-hidden="true">{displayLabel}</span>
    </span>
  );
}

/** Keyboard-activatable chat override menu; empty inherits the elected agent then Admin preference. */
export function EffortChipSelect({ level, effective, source, options, disabled, errorId, onChange }: {
  readonly level: string;
  readonly effective: string | null;
  readonly source: 'chat' | 'agent' | 'admin' | 'model' | 'fallback';
  readonly options: readonly EffortChoice[];
  readonly disabled: boolean;
  readonly errorId?: string;
  readonly onChange?: (level: string) => void;
}) {
  const hasLevel = options.some((option) => option.value === level);
  const sourceLabel = source === 'chat' ? 'chat override' : source === 'agent' ? 'agent default' : source === 'model' ? 'model default' : source === 'fallback' ? 'model fallback' : 'Admin default';
  const effectiveOption = options.find((option) => option.value === effective);
  const disabledReason = options.length === 1 ? options[0].disabledReason : undefined;
  const disabledLabel = disabledReason ? effortLabel(options[0]) : undefined;
  const effectiveLabel = effectiveOption ? effortLabel(effectiveOption) : effective === null || effective === '' ? 'not reported' : effortLevelLabel(effective);
  const kindLabel = options[0]?.value === NO_EFFORT_VALUE ? 'Effort' : 'Thinking';
  const note = (effectiveOption ?? options[0])?.note;
  const noteText = note ? ` ${note}` : '';
  return (
    <label
      className={`gormlinComposer__chip gormlinComposer__chip--effort gormlinComposer__effortChip${hasLevel ? '' : ' gormlinComposer__chip--empty'}`}
      title={disabledReason ? `${disabledLabel}: ${disabledReason}` : `${effectiveLabel}, from ${sourceLabel}.${noteText}`}
      aria-disabled={disabledReason ? true : undefined}
      aria-label={disabledReason ? `${kindLabel}: ${disabledLabel}. ${disabledReason}` : `Effective effort: ${effectiveLabel}, from ${sourceLabel}. ${hasLevel ? `Selection: ${effortLabel(options.find((option) => option.value === level)!)}` : 'Selection unavailable'}.${noteText}`}
    >
      <select
        className="gormlinComposer__effortChipSelect gormlin-focus-ring"
        aria-label={disabledReason ? `${kindLabel}: ${disabledLabel}. ${disabledReason}` : `Chat effort override. Effective effort is ${effectiveLabel}, from ${sourceLabel}.${noteText}`}
        aria-describedby={errorId}
        data-effort-value={hasLevel ? level : ''}
        value={hasLevel ? level : ''}
        disabled={disabled || options.length === 0 || disabledReason !== undefined}
        onChange={(event) => onChange?.(event.target.value)}
      >
        {hasLevel ? null : <option value="">Unavailable</option>}
        {options.map((option) => <option key={option.value} value={option.value}>{option.value === NO_EFFORT_VALUE && !option.label ? 'No effort' : effortLabel(option)}</option>)}
      </select>
      <ChipChevron />
    </label>
  );
}

function permissionTierLabel(tier: 'plan' | 'project' | 'full'): string {
  return tier === 'plan' ? 'Plan' : tier === 'project' ? 'Project' : 'Full access';
}

function permissionTierSource(source: NonNullable<ComposerChipState['accessTier']>['source']): string {
  if (source === 'conversation') return 'set for this conversation';
  if (source === 'standing_agent') return "from this standing agent's default";
  if (source === 'admin_default') return 'from the Admin default';
  return "from Gormlin's full access fallback";
}

/** Native select keeps the Effort chip's keyboard behavior while the face shows the resolved tier. */
export function AccessChip({ permission, defaultTier, disabled, error, errorId, onChange }: {
  readonly permission: ComposerChipState['accessTier'];
  readonly defaultTier?: PermissionTier | null;
  readonly disabled: boolean;
  readonly error?: string | null;
  readonly errorId?: string;
  readonly onChange?: (tier: PermissionTier | null) => void;
}) {
  if (permission === null) return <span role="status" className="gormlinComposer__chip gormlinComposer__chip--access">Access unavailable</span>;
  const label = permissionTierLabel(permission.tier);
  const inheritedLabel = permissionTierLabel(permission.source === 'conversation' ? defaultTier ?? permission.tier : permission.tier);
  const source = permissionTierSource(permission.source);
  const description = `Permission tier: ${label}, ${source}. Choose this conversation's tier.`;
  return (
    <>
      <label className={`gormlinComposer__chip gormlinComposer__chip--access gormlinComposer__accessChip${permission.tier === 'full' ? ' gormlinComposer__chip--elevated' : ''}`}
        title={description} data-tier-source={permission.source}>
        <span className="gormlinComposer__accessChipLabel" aria-hidden="true">{label}</span>
        <ChipChevron />
        <select className="gormlinComposer__accessChipSelect gormlin-focus-ring" aria-label={description} title={description}
          aria-describedby={error ? errorId : undefined} value={permission.source === 'conversation' ? permission.tier : 'default'}
          disabled={disabled} onChange={(event) => onChange?.(event.target.value === 'default' ? null : event.target.value as PermissionTier)}>
          <option value="default">Default ({inheritedLabel})</option>
          <option value="plan">Plan</option>
          <option value="project">Project</option>
          <option value="full">Full access</option>
        </select>
      </label>
      {error && <span id={errorId} className="gormlinComposer__accessError" role="alert">{error}</span>}
    </>
  );
}

export function BindingChipSelect({ bindings, options = [], selectedRouteModel, preferredSelection = false, preferenceReason = '', disabled, loading = false, onFocus, onChange, onSetDefault, onOpenAdmin, prefs: hostPrefs }: {
  readonly bindings: readonly ComposerBinding[];
  readonly options?: readonly ComposerModelOption[];
  readonly selectedRouteModel?: RouteModelChoice | null;
  readonly preferredSelection?: boolean;
  readonly preferenceReason?: string;
  readonly disabled: boolean;
  readonly loading?: boolean;
  readonly onFocus?: () => void;
  readonly onChange?: (optionKey: string) => void;
  readonly onSetDefault?: () => void;
  readonly onOpenAdmin?: () => void;
  /** Host-held pins and recents; absent only where no host is connected. */
  readonly prefs?: ModelPickerPrefsController;
}) {
  const selectedOption = options.find((option) => selectedRouteModel && option.routeModel
    && sameRouteModelSelection(option.routeModel, selectedRouteModel)) ?? options.find((option) => selectedRouteModel && !option.routeModel
      && option.accountId === selectedRouteModel.account_id && option.routeId === selectedRouteModel.route_instance_id
      && option.modelId === selectedRouteModel.vendor_model_id && option.mode === selectedRouteModel.execution_mode);
  const model = selectedRouteModel?.vendor_model_id || (selectedRouteModel?.pool_id ? selectedOption?.label ?? 'Route pool' : 'Choose model');
  const modelLabel = selectedOption?.label || model;
  const account = selectedRouteModel ? selectedOption?.shortname ?? selectedRouteModel.account_id : undefined;
  // Inventory is advisory (contract v2): Send still sends this exact model.
  // The chip says when the current route listing does not confirm it.
  const inventory = selectedRouteModel && !selectedRouteModel.explicit_unverified
    ? selectedOption?.unavailableReason?.startsWith('Model unavailable:') ? selectedOption.unavailableReason
      : inventoryMark(selectedOption?.inventoryStatus ?? (selectedOption ? undefined : loading ? 'reading' : 'unchecked')) : undefined;
  const inventoryNote = inventory ? selectedOption?.modelNote ?? (loading ? 'Reading the selected route’s current models.' : 'The current route models have not been read yet.') : undefined;
  const [open, setOpen] = useState(false);
  const [visibleCount, setVisibleCount] = useState(MODEL_PAGE);
  const [query, setQuery] = useState('');
  const [filters, setFilters] = useState<PickerFilters>(DEFAULT_PICKER_FILTERS);
  const prefs = hostPrefs ?? NO_PICKER_PREFS;
  const searchRef = useRef<HTMLInputElement | null>(null);
  const searchOnOpen = useRef(true);
  const [focusRequest, setFocusRequest] = useState(0);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const restoringFocus = useRef(false);
  const optionRefs = useRef(new Map<string, HTMLButtonElement>());
  const menuFocus = useRef(new ComposerModelMenuFocus());
  const selectedKey = selectedOption?.key;
  const arranged = useMemo(() => arrangeModels(options, { pins: prefs.pins, recents: prefs.recents, filters, query }), [options, prefs.pins, prefs.recents, filters, query]);
  const shown = useMemo(() => arranged.entries.slice(0, visibleCount), [arranged, visibleCount]);
  // Auto is always offered; the menu is still empty when no provider model or pool sits beside it.
  const noModels = options.every((option) => isAutoPickerKey(option.key));
  const navigableChoices = useMemo(() => shown.filter((entry) => !entry.disabledReason).map((entry) => entry.model), [shown]);
  const requestOptionFocus = (key: string | undefined) => { menuFocus.current.request(key ?? ''); setFocusRequest((value) => value + 1); };
  const begin = (edge: 'first' | 'last' | 'selected' = 'selected') => {
    // Opening from the chip focuses the search box (see the effect below); End/ArrowUp land on the last row.
    searchOnOpen.current = edge === 'selected';
    if (edge !== 'selected') requestOptionFocus(edge === 'last' ? navigableChoices[navigableChoices.length - 1]?.key : navigableChoices[0]?.key);
    setOpen(true);
  };
  const close = (returnFocus = false) => {
    menuFocus.current.cancel();
    setOpen(false);
    if (returnFocus) { restoringFocus.current = true; triggerRef.current?.focus(); }
  };
  useEffect(() => {
    if (!open) { menuFocus.current.cancel(); return; }
    menuFocus.current.flush(navigableChoices[0]?.key, (key) => optionRefs.current.get(key));
  }, [focusRequest, navigableChoices, open]);
  const wasOpen = useRef(false);
  useEffect(() => {
    if (open && !wasOpen.current) { setQuery(''); setVisibleCount(MODEL_PAGE); if (searchOnOpen.current) searchRef.current?.focus(); }
    wasOpen.current = open;
  }, [open]);
  const move = (key: string, delta: number) => {
    const index = navigableChoices.findIndex((option) => option.key === key);
    const next = navigableChoices[(index + delta + navigableChoices.length) % navigableChoices.length];
    if (next) requestOptionFocus(next.key);
  };
  const optionKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>, option: ComposerModelOption) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); move(option.key, event.key === 'ArrowDown' ? 1 : -1); }
    else if (event.key === 'Home' || event.key === 'End') { event.preventDefault(); begin(event.key === 'Home' ? 'first' : 'last'); }
    else if (event.key === 'Escape') { event.preventDefault(); close(true); }
  };
  return (
    <div className="gormlinComposer__chip gormlinComposer__chip--model gormlinComposer__bindingChip" onBlur={(event) => {
      if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOpen(false);
    }}>
      <span className="gormlinComposer__chipDot" aria-hidden="true" />
      <button ref={triggerRef} type="button" className="gormlinComposer__bindingChipSelect gormlin-focus-ring"
        aria-label={`${selectedRouteModel ? 'Selected model for next message' : 'Message model'}: ${account ? `${account} · ` : ''}${modelLabel}${modelLabel !== model ? `, model ID ${model}` : ''}${selectedOption?.routeLabel ? `, route ${selectedOption.routeLabel}` : ''}${selectedRouteModel?.explicit_unverified ? ', unverified model ID' : ''}${inventory ? `, ${inventory}. ${inventoryNote}` : ''}`}
        title={`${account ? `${account} · ` : ''}${modelLabel}${modelLabel !== model ? ` (${model})` : ''}${inventory ? `\n${inventory}: ${inventoryNote}` : ''}`}
        aria-expanded={open} disabled={disabled} onFocus={() => {
          if (restoringFocus.current) restoringFocus.current = false; else onFocus?.();
        }}
        onClick={() => open ? close() : begin()} onKeyDown={(event) => {
          if (event.key === 'ArrowDown' || event.key === 'Enter' || event.key === ' ') { event.preventDefault(); begin('selected'); }
          else if (event.key === 'ArrowUp') { event.preventDefault(); begin('last'); }
        }}>
        <span className="gormlinComposer__bindingChipText">{account && <><span className="gormlinComposer__modelPrefix">{account} ·&nbsp;</span><wbr /></>}<span className="gormlinComposer__modelChoiceName">{modelLabel}</span>{selectedRouteModel?.explicit_unverified ? ' · unverified' : ''}{inventory && <span className="gormlinComposer__inventoryMark" data-inventory-status={selectedOption?.inventoryStatus ?? 'unchecked'}> · {inventory}</span>}{preferredSelection && <small className="gormlinComposer__bindingChipContext">Preferred · {account} / {selectedOption?.routeLabel ?? selectedRouteModel?.route_instance_id} · {selectedRouteModel?.execution_mode}</small>}</span>
        <ChipChevron />
      </button>
      {open && <div className="gormlinComposer__modelMenu">
        <ModelPickerControls query={query} onQuery={(value) => { setQuery(value); setVisibleCount(MODEL_PAGE); }} filters={filters}
          onFilters={(next) => { setFilters(next); setVisibleCount(MODEL_PAGE); }} hidden={arranged.hiddenByFilters} searchRef={searchRef}
          onSearchKeyDown={(event) => {
            if (event.key === 'ArrowDown') { event.preventDefault(); requestOptionFocus(navigableChoices[0]?.key); }
            else if (event.key === 'Escape') { event.preventDefault(); close(true); }
          }} />
        {preferenceReason && <p className="gormlinComposer__modelEmpty" role="status">{preferenceReason}</p>}
        {prefs.error && <p className="gormlinComposer__modelEmpty" role="alert">{prefs.error}</p>}
        <ModelPickerList entries={shown} selectedKey={selectedKey} pins={prefs.pins} optionRefs={optionRefs}
          onNavigate={optionKeyDown} onTogglePin={prefs.pin}
          onSelect={(choice, key) => {
            // Recents name a provider account's model (the host checks the account); a pool has none and keeps its own group.
            if (!choice.pool_id) prefs.use(choice.account_id, choice.vendor_model_id);
            onChange?.(key); close(true);
          }} />
        {arranged.entries.length > shown.length && <button type="button" className="gormlinComposer__modelAdmin target-size"
          onClick={() => setVisibleCount((value) => value + MODEL_PAGE)}>Show more models ({arranged.entries.length - shown.length})</button>}
        {onSetDefault && selectedRouteModel && <button type="button" className="gormlinComposer__modelAdmin target-size"
          onClick={() => { onSetDefault(); close(true); }}>Use as default for new chats</button>}
        {/* Typed model IDs are not offered (AMENDMENTS: Model picker, L09). */}
        {noModels && <div className="gormlinComposer__modelEmpty" role="status">{loading ? 'Looking for models…' : 'No models observed'}</div>}
        {onOpenAdmin && noModels && !loading && <button type="button" className="gormlinComposer__modelAdmin target-size" onClick={onOpenAdmin}>Set up a provider in Admin</button>}
      </div>}
    </div>
  );
}

export function BindingDetails({ binding }: { readonly binding: ComposerBinding | undefined }) {
  if (binding === undefined) {
    return <p className="gormlinComposer__bindingNotice" role="status">The selected binding is no longer published by the host.</p>;
  }
  return (
    <details className="gormlinComposer__bindingDetails" role="group">
      <summary className="target-size">Binding details</summary>
      <p>Model <code>{binding.vendor_model_id ?? 'unavailable'}</code> · Mode <code>{binding.execution_mode}</code> · Account {binding.account_label || binding.account_id}{binding.billing_lane_id ? ` · Payer ${binding.billing_lane_label || binding.billing_lane_id}` : ''}{binding.route_label ? ` · Route ${binding.route_label}` : ''}</p>
    </details>
  );
}
