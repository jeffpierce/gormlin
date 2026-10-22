import type { KeyboardEvent } from 'react';
import type { ComposerModelOption } from './useComposerModelOptions';
import type { RouteModelChoice } from './routeModelChoice';
import { activateComposerModelOption, canSelectComposerModel } from './composerModelOption';
import { releaseDateOf } from './modelLineGroups';
import { composerModelNote, composerModelReason } from './composerModelReason';
import { imageInputLabel, imageInputSupport } from '../bridge/modelCapabilities';

export function ComposerModelChoiceRow({ option, selected, duplicateDisplayLabel = false, optionRef, onNavigate, onSelect }: {
  readonly option: ComposerModelOption; readonly selected: boolean;
  readonly duplicateDisplayLabel?: boolean;
  readonly optionRef?: (node: HTMLButtonElement | null) => void;
  readonly onNavigate: (event: KeyboardEvent<HTMLButtonElement>, option: ComposerModelOption) => void;
  readonly onSelect: (choice: RouteModelChoice, key: string) => void;
}) {
  const choose = () => { activateComposerModelOption(option, onSelect); };
  const released = releaseDateOf(option);
  const chronology = released ? `Released · ${released.slice(0, 10)}` : 'Release date unavailable';
  const caption = [chronology, option.routeModel?.explicit_unverified ? 'Unverified model ID' : '',
    option.mode ? option.mode === 'native_agent' ? 'Native agent' : 'Ordinary' : '',
    option.modelId ? imageInputLabel[imageInputSupport(option.capabilities)] : '',
    duplicateDisplayLabel && option.modelId ? `Model ID: ${option.modelId}` : option.modelId !== option.label ? option.modelId : '',
    composerModelReason(option.unavailableReason) ?? composerModelNote(option.modelNote)].filter(Boolean).join(' · ');
  return <button type="button" className="gormlinComposer__modelChoice" tabIndex={0}
    aria-pressed={selected} aria-disabled={!canSelectComposerModel(option)}
    ref={optionRef} onClick={choose} onKeyDown={(event) => onNavigate(event, option)}>
    <span className="gormlinComposer__modelOptionName">
      {option.modelId && <><span className="gormlinComposer__modelPrefix">{option.shortname} · </span><wbr /></>}
      <span className="gormlinComposer__modelChoiceName">{option.label}</span>
    </span>
    {caption && <span className="gormlinComposer__modelOptionMeta">{caption}</span>}
  </button>;
}
