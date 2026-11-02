import { CodexInstallPanel } from './CodexInstallPanel';
/**
 * Question 1: "Who is your provider?"
 *
 * One question, one answer, one state row, one next control. The dropdown is
 * Jeff's route list in Jeff's order (providerRoutes.ts); picking one runs
 * discovery behind the scenes and the screen reports what the host saw. Nothing
 * here names an environment variable, a file path or an endpoint, and nothing
 * asks the person a fact about their own machine.
 *
 * Installation requires a consent panel. Claude sign-in launches directly when
 * the operator selects that action.
 */
import type { RefObject } from 'react';
import type { AddAccountController } from '../admin/useAddAccount';
import { ClaudeCodeConsentPanel } from './ClaudeCodeConsentPanel';
import { OnboardingAPIKeyField } from './OnboardingAPIKeyField';
import { OnboardingStateRow } from './OnboardingStateRow';
import { KeySourceChoice } from './KeySourceChoice';
import { PROVIDER_ROUTES, type ProviderRouteId } from '../providers/providerRoutes';
import { providerKeyGuidance } from '../providers/providerKeyGuidance';
import { stateFor } from '../state-vocab';

export interface OnboardingProviderQuestionProps {
  readonly account: AddAccountController;
  readonly busy: boolean;
  readonly heading: RefObject<HTMLHeadingElement>;
  readonly selectedAccount?: string;
}

/** Claude Code's install is long-running, so its Run control says what it starts. */
const RUN_LABEL = 'Run the install';
const PANEL_TITLE = 'Install Claude Code';

export function OnboardingProviderQuestion({ account, busy, heading, selectedAccount }: OnboardingProviderQuestionProps) {
  const { route, screen, setup, apiKeys } = account;
  const guidance = account.keyGuidance ? providerKeyGuidance[account.keyGuidance] : undefined;
  const panelOpen = setup.panel !== 'none' || account.codexInstall.panelOpen;
  return <section className="setup__question">
    <h2 ref={heading} tabIndex={-1}>Who is your provider?</h2>
    <div className="setup__field">
      <label htmlFor="setup-provider-route">Provider</label>
      <select id="setup-provider-route" value={route.id} disabled={busy || setup.busy || panelOpen}
        onChange={(event) => account.setRoute(event.target.value as ProviderRouteId)}>
        {PROVIDER_ROUTES.map((item) => <option key={item.id} value={item.id}>{item.label}</option>)}
      </select>
      <span className={`onboarding__chip onboarding__chip--${route.cost.kind}`}>{route.cost.text}</span>
    </div>

    {selectedAccount && <p>Current account: <strong>{selectedAccount}</strong>. Continue keeps this exact account and provider route.</p>}
    <OnboardingStateRow state={screen.state} line={screen.line} cause={screen.cause} />
    {account.keyChoiceOffered && <KeySourceChoice value={account.keyChoice} onChange={account.setKeyChoice}
      disabled={busy} className="setup__field" />}
    {account.route.id === 'openai-codex' && screen.source && <p>{account.codexSignInLine}</p>}
    {screen.link !== undefined && <p className="setup__link">
      <a href={screen.link.url} target="_blank" rel="noreferrer">{screen.link.label}</a>
    </p>}

    {/* Key guidance is mandatory wherever a paste field appears: where to get it, the link, what it looks like. */}
    {screen.pasteKey && route.apiKeyProvider !== undefined && guidance !== undefined && <OnboardingAPIKeyField
      provider={route.apiKeyProvider} label={`${route.label} key`} placeholder={guidance.placeholder}
      controller={apiKeys} describedBy="setup-key-state" disabled={busy} />}

    {account.codexInstall.panelOpen && <CodexInstallPanel installer={account.codexInstall} />}

    {setup.panel === 'install' && <ClaudeCodeConsentPanel title={PANEL_TITLE}
      commandLine={setup.commandLine}
      state={setup.progress?.state} line={setup.progress?.line} cause={setup.progress?.cause}
      busy={setup.busy} runLabel={RUN_LABEL}
      onRun={() => void account.runSetupCommand()} onCancel={setup.close} />}

    {!panelOpen && setup.progress !== null && <OnboardingStateRow state={setup.progress.state}
      line={setup.progress.line} cause={setup.progress.cause} />}

    {!panelOpen && <div className="setup__actions">
      {screen.controls.includes('install') && <button type="button" className="setup__primary"
        disabled={busy || setup.busy} onClick={account.route.id === 'openai-codex' ? account.codexInstall.open : setup.openInstall}>Install {account.route.id === 'openai-codex' ? 'Codex' : 'Claude Code'}</button>}
      {screen.controls.includes('sign-in') && <button type="button" className="setup__primary"
        disabled={busy || setup.busy} onClick={() => void setup.launchSignIn()}>Sign in</button>}
      {screen.controls.includes('choose-file') && <button type="button"
        disabled={busy || account.filePickPending} onClick={account.pickFile}>Choose a different file</button>}
      {screen.controls.includes('check-again') && <button type="button"
        disabled={busy || setup.busy} onClick={() => void account.recheck()}>Check again</button>}
    </div>}
    {account.connecting && <button type="button" disabled={account.cancelPending}
      onClick={() => void account.cancelConnect()}>{account.cancelPending ? 'Requesting cancellation…' : 'Cancel connection'}</button>}
    {account.filePickError && <OnboardingStateRow state={stateFor('failed')}
      line={account.filePickError} live="alert" />}
    {account.connectHold && <OnboardingStateRow state={stateFor('holding')}
      line={account.connectHold} live="status" />}
  </section>;
}

export default OnboardingProviderQuestion;
