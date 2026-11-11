import type { KeyboardEvent } from 'react';
import type { ComposerModelOption } from './useComposerModelOptions';
import type { RouteModelChoice } from './routeModelChoice';
import { activateComposerModelOption, canSelectComposerModel } from './composerModelOption';
import { releaseDateOf } from './modelLineGroups';
import { composerModelNote, composerModelReason } from './composerModelReason';
import { imageInputLabel, imageInputSupport } from '../bridge/modelCapabilities';

export function ComposerModelChoiceRow({ option, selected, duplicateDisplayLabel = false, extraReason, facts, optionRef, onNavigate, onSelect }: {
  readonly option: ComposerModelOption; readonly selected: boolean;
  readonly duplicateDisplayLabel?: boolean;
  /** Picker-level disable (for example the Tool calling filter); shown as the row's reason. */
  readonly extraReason?: string;
  /** Context length and price line. */
  readonly facts?: string;
  readonly optionRef?: (node: HTMLButtonElement | null) => void;
  readonly onNavigate: (event: KeyboardEvent<HTMLButtonElement>, option: ComposerModelOption) => void;
  readonly onSelect: (choice: RouteModelChoice, key: string) => void;
}) {
  const choose = () => { if (!extraReason) activateComposerModelOption(option, onSelect); };
  const released = releaseDateOf(option);
  // A pool row (a saved pool or Auto) is not one model: it has no release date or image facts of its own.
  const model = !option.routeModel?.pool_id;
  const chronology = !model ? '' : released ? `Released · ${released.slice(0, 10)}` : 'Release date unavailable';
  const caption = [facts, extraReason, chronology, option.routeModel?.explicit_unverified ? 'Unverified model ID' : '',
    // Only the unusual mode is named. "Ordinary" is the host's word for every other row and told the operator nothing (Jeff, 2026-11-10).
    option.mode === 'native_agent' ? 'Native agent' : '',
    option.modelId && model ? imageInputLabel[imageInputSupport(option.capabilities)] : '',
    duplicateDisplayLabel && option.modelId ? `Model ID: ${option.modelId}` : option.modelId !== option.label ? option.modelId : '',
    composerModelReason(option.unavailableReason) ?? composerModelNote(option.modelNote)].filter(Boolean).join(' · ');
  return <button type="button" className="gormlinComposer__modelChoice" tabIndex={0}
    aria-pressed={selected} aria-disabled={!canSelectComposerModel(option) || extraReason !== undefined}
    title={extraReason ?? option.detail}
    ref={optionRef} onClick={choose} onKeyDown={(event) => onNavigate(event, option)}>
    <span className="gormlinComposer__modelOptionName">
      {option.modelId && <><span className="gormlinComposer__modelPrefix">{option.shortname} ·</span>{' '}<wbr /></>}
      <span className="gormlinComposer__modelChoiceName">{option.label}</span>
    </span>
    {caption && <span className="gormlinComposer__modelOptionMeta">{caption}</span>}
  </button>;
}
