import { renderToStaticMarkup } from 'react-dom/server';
import { OllamaSetupPanel } from '../../src/onboarding/OllamaSetupPanel';
import { ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady } from '../../src/onboarding/ollamaSetupState';

export { ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady };
export const renderOllamaSetup = (setup: Parameters<typeof OllamaSetupPanel>[0]['setup']): string =>
  renderToStaticMarkup(<OllamaSetupPanel setup={setup} />);
