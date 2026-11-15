import { renderToStaticMarkup } from 'react-dom/server';
import { OllamaSetupPanel } from '../../src/onboarding/OllamaSetupPanel';
import { OllamaSetupOwner, ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady } from '../../src/onboarding/ollamaSetupState';

export { OllamaSetupOwner, ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady };
export { onboardingLocalRequests } from '../../src/bridge/onboardingLocalClient';
export const renderOllamaSetup = (setup: Parameters<typeof OllamaSetupPanel>[0]['setup']): string =>
  renderToStaticMarkup(<OllamaSetupPanel setup={setup} />);
