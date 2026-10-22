/**
 * The consent screen for the Claude Code installation
 * (contracts/catalog/claude-code-setup.v1.md). It shows the exact command line
 * that will run, and the Run control sends that same string back as the request's
 * consent field, which the host compares before starting anything.
 *
 * That is why this panel takes `commandLine` rather than composing one:
 *  - the install's line is a fixed constant of the contract, so the page holds it;
 * The sign-in action does not use this panel.
 */
import { OnboardingStateRow } from './OnboardingStateRow';
import type { PresentationState } from '../state-vocab';

export interface ClaudeCodeConsentPanelProps {
  readonly title: string;
  /** The exact string that will run, character for character. */
  readonly commandLine: string;
  /** The live row while the command runs, and the terminal row after it. */
  readonly state?: PresentationState;
  readonly line?: string;
  readonly cause?: string;
  readonly busy: boolean;
  readonly runLabel: string;
  readonly onRun: () => void;
  readonly onCancel: () => void;
}

export function ClaudeCodeConsentPanel({ title, commandLine, state, line, cause,
  busy, runLabel, onRun, onCancel }: ClaudeCodeConsentPanelProps) {
  return <section className="setup__consent" aria-label={title}>
    <h3>{title}</h3>
    <p className="setup__consentLede">This is exactly what runs:</p>
    <pre className="setup__consentCommand"><code>{commandLine}</code></pre>
    {state !== undefined && line !== undefined && <OnboardingStateRow state={state} line={line} cause={cause} />}
    <div className="setup__consentActions">
      <button type="button" className="setup__primary" disabled={busy} onClick={onRun}>{runLabel}</button>
      <button type="button" disabled={busy} onClick={onCancel}>Back</button>
    </div>
  </section>;
}

export default ClaudeCodeConsentPanel;
