// First import: listeners must exist before the App module graph evaluates.
import './shell/scriptErrorReporter';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
// App-level token wiring: colors.css, spacing.css and typography.css register
// their custom properties on :root before any component stylesheet resolves
// them. This import is the canonical one; leaf stylesheets that also @import
// the token index are deduplicated by the bundler.
import './tokens/index.css';
import { startBrowserRuntime } from './bridge/browserRuntime';
import { ramWitness } from './bridge/ramWitness';
import { installFileDropGuard } from './shell/fileDropGuard';

installFileDropGuard();

const rootElement = document.getElementById('root');

if (rootElement === null) {
  throw new Error('The application root element is missing.');
}

// Install the browser channel and open its socket before the shell's module graph loads: the connection and
// HostReady run while the App chunk downloads, and the shell's recovery picks them up when it mounts.
startBrowserRuntime();
void import('./App').then(({ default: App }) => {
  createRoot(rootElement).render(<StrictMode><App /></StrictMode>);
  // Scratch pilot witness (host-3410 W7): this module runs once per page load,
  // and the call sits outside StrictMode so a double-mounted effect cannot run
  // the seeded-history lanes twice. It reads through the page's own bridge.
  void ramWitness();
});
