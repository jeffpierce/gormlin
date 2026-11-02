// First import: listeners must exist before the App module graph evaluates.
import './shell/scriptErrorReporter';
import { blockFileDropNavigation } from './shell/blockFileDropNavigation';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
// App-level token wiring: colors.css, spacing.css and typography.css register
// their custom properties on :root before any component stylesheet resolves
// them. This import is the canonical one; leaf stylesheets that also @import
// the token index are deduplicated by the bundler.
import './tokens/index.css';
import App from './App';

blockFileDropNavigation(window);

const rootElement = document.getElementById('root');

if (rootElement === null) {
  throw new Error('The application root element is missing.');
}

createRoot(rootElement).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
