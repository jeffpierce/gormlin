// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import '../../../src/onboarding/onboarding.css';
import '../../../src/onboarding/setup-conversation.css';
import '../../../src/admin/generalPanel.css';
import { StrictMode, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { OnboardingModelQuestion } from '../../../src/onboarding/OnboardingModelQuestion';
import { PersonNameFields } from '../../../src/admin/PersonNameFields';
import { personNameProblem } from '../../../src/onboarding/personName';
import type { PersonNameField } from '../../../src/onboarding/usePersonName';
import type { PrimaryAgentFields } from '../../../src/onboarding/usePrimaryAgentFields';
import type { RouteModels } from '../../../src/onboarding/useRouteModels';
import './your-name-fixture.css';

const noop = () => undefined;
const MODELS: RouteModels = { choices: [{ id: 'fixture-model', label: 'Fixture model' }, { id: 'fixture-small', label: 'Fixture small' }],
  listing: false, observed: true, failure: null, refresh: noop, stale: false, preferred: 'fixture-model' };

/**
 * The real primary-agent setup step with no host: the agent's name, what it should call the person, the model and the
 * thinking level. Both names and the model are live, so typing shows the label and the rule's sentence change.
 */
function SetupState({ id, title, initial }: { readonly id: string; readonly title: string; readonly initial: string }) {
  const heading = useRef<HTMLHeadingElement>(null);
  const [agent, setAgent] = useState('Prime');
  const [level, setLevel] = useState('medium');
  const [model, setModel] = useState('fixture-model');
  const [value, setValue] = useState(initial);
  const primary: PrimaryAgentFields = { loaded: true, name: agent, level, saving: false, error: '', setName: setAgent, setLevel,
    read: noop, save: async () => true };
  const person: PersonNameField = { loaded: true, value, problem: personNameProblem(value), aboutDatabase: 'about', saving: false, error: '',
    setValue, read: noop, save: async () => true };
  return <section className="yourName__state" id={id} aria-label={title}>
    <p className="yourName__caption">{title}</p>
    <div className="onboarding setup"><main className="onboarding__main"><div className="onboarding__content">
      <OnboardingModelQuestion route={{ label: 'Fixture host' }} models={MODELS} modelId={model} busy={false} onModel={setModel}
        primary={primary} person={person} heading={heading} />
    </div></main></div>
  </section>;
}

/** The real Admin › General field, with the saved value and a live draft. */
function AdminState({ id, title, saved, initial }: { readonly id: string; readonly title: string; readonly saved: string; readonly initial: string }) {
  const [draft, setDraft] = useState(initial);
  return <section className="yourName__state yourName__state--admin" id={id} aria-label={title}>
    <p className="yourName__caption">{title}</p>
    <div className="generalPanel"><PersonNameFields draft={draft} saved={saved} disabled={false} onChange={setDraft} /></div>
  </section>;
}

createRoot(document.getElementById('root')!).render(<StrictMode>
  <main className="yourName">
    <SetupState id="setup-empty" title="Setup, primary agent step: empty" initial="" />
    <SetupState id="setup-filled" title="Setup, primary agent step: filled" initial="Zoë" />
    <SetupState id="setup-invalid" title="Setup, primary agent step: invalid" initial="Sam2!" />
    <AdminState id="admin-saved" title="Admin › General: saved" saved="李雷" initial="李雷" />
    <AdminState id="admin-invalid" title="Admin › General: edited, invalid" saved="李雷" initial="李雷 2" />
  </main>
</StrictMode>);
