import { renderToStaticMarkup } from 'react-dom/server.browser';
import { BindingChipSelect } from '../../src/shell/ComposerChips';
import { ComposerModelChoiceRow } from '../../src/shell/ComposerModelChoiceRow';
import type { ComposerModelOption } from '../../src/shell/useComposerModelOptions';

export { composerModelOption, activateComposerModelOption } from '../../src/shell/composerModelOption';
export { ComposerModelChoiceRow } from '../../src/shell/ComposerModelChoiceRow';
export function renderChoice(option: ComposerModelOption) {
  return renderToStaticMarkup(<ComposerModelChoiceRow option={option} selected={false} onNavigate={() => undefined} onSelect={() => undefined} />);
}
export function renderSelectedChoice(option: ComposerModelOption) {
  return renderToStaticMarkup(<BindingChipSelect bindings={[]} options={[option]} selectedBindingId=""
    selectedRouteModel={option.routeModel} disabled={false} />);
}
