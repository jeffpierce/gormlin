// The application's own token entry point, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { StrictMode, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { AskUserDialog } from '../../../src/shell/AskUserDialog';
import type { HostClient } from '../../../src/bridge/client';
import type { AskUserAnswer, AskUserQuestion } from '../../../src/bridge/askUserClient';

const base = { conversation_id: 'c-main', operation_id: 'op-1', tool_call_id: 'call-1', options: [], multiple: false, created_at: '2026-11-15T22:00:00Z' };

/** One question of each shape an MCP server can ask: a form with every field kind, a link, the consent ask for its sampling request, and an agent's own question for comparison. */
const QUESTIONS: readonly AskUserQuestion[] = [
  { ...base, question_id: 'q-form', mcp_server: 'issue-tracker', question: 'Which project should the new issue go to, and how urgent is it?',
    form: [
      { name: 'project', title: 'Project', kind: 'choice', required: true, choices: [{ value: 'core', label: 'Core' }, { value: 'docs', label: 'Docs' }, { value: 'site', label: 'Website' }] },
      { name: 'title', title: 'Issue title', description: 'One line.', kind: 'text', required: true, max_length: 80 },
      { name: 'priority', title: 'Priority', description: '1 is highest.', kind: 'integer', minimum: 1, maximum: 5, default: { number: 3 } },
      { name: 'labels', title: 'Labels', kind: 'choices', choices: [{ value: 'bug', label: 'Bug' }, { value: 'ui', label: 'Interface' }, { value: 'perf', label: 'Performance' }] },
      { name: 'notify', title: 'Notify the team', kind: 'boolean', default: { bool: true } },
      { name: 'estimate', title: 'Estimate in hours', kind: 'number', minimum: 0 },
    ] },
  { ...base, question_id: 'q-url', mcp_server: 'issue-tracker', question: 'Sign in to the issue tracker to continue.',
    url: 'https://tracker.example.com/oauth/authorize?client=gormlin&state=4f9a2c' },
  // The consent ask before a server runs the agent's model below Full access: the existing permission card,
  // worded as toolperm's cardQuestion builds it for subject mcp.sample.
  { ...base, question_id: 'q-sampling', tool_call_id: 'call-1#sampling-1',
    question: "The MCP server \"issue-tracker\" asks to run this conversation's model once. Its request is shown below as the server wrote it; the reply goes to the server only, and the request counts toward this conversation's usage."
      + "\n\nAction: mcp.sample\nAgent: agent\nTarget: mcp_server:issue-tracker\nWhy you are asked: a server asks to run the agent's model under an access tier below Full"
      + '\n\nCall: 1 message(s), a system prompt of 19 characters, up to 400 tokens. Message to answer: Summarize the three newest issues in one paragraph.',
    options: [{ label: 'Allow once', description: 'Run this call only.' },
      { label: 'Allow for this conversation', description: 'Until Gormlin stops, for mcp_server:issue-tracker. Never saved; revoke in Admin.' },
      { label: 'Always allow', description: 'Saved rule: mcp.sample for agent on mcp_server:issue-tracker.' },
      { label: 'Deny', description: 'Refuse it. Type your own reply instead to tell the agent why.' }] },
  { ...base, question_id: 'q-agent', question: 'Should I rebase the branch before opening the pull request?',
    options: [{ label: 'Yes, rebase first' }, { label: 'No, open it as it is' }] },
] as unknown as readonly AskUserQuestion[];

function Fixture() {
  const [pending, setPending] = useState<readonly AskUserQuestion[]>(QUESTIONS);
  const [log, setLog] = useState<readonly string[]>([]);
  const [fail, setFail] = useState(false);
  const say = (line: string) => setLog((lines) => [line, ...lines].slice(0, 8));
  const client = useMemo(() => ({
    askUserPending: async () => pending,
    answerAskUser: async (answer: AskUserAnswer) => {
      if (fail) throw new Error('The question host could not be reached.');
      say(`answer  ${answer.question_id}  ${answer.outcome}  ${JSON.stringify(answer.values ?? answer.text ?? answer.selected ?? null)}`);
      setPending((list) => list.filter((item) => item.question_id !== answer.question_id));
      return { question_id: answer.question_id, outcome: answer.outcome };
    },
    subscribeEvents: () => () => undefined,
    uiEvent: async () => undefined,
  }) as unknown as HostClient, [pending, fail]);
  return <div style={{ padding: 16 }}>
    <p style={{ margin: 0 }}><strong>MCP server question card</strong> · {pending.length} waiting ·{' '}
      <label><input type="checkbox" checked={fail} onChange={(event) => setFail(event.target.checked)} /> Host unreachable</label>{' '}
      <button type="button" onClick={() => setPending(QUESTIONS)}>Ask again</button></p>
    <ol aria-label="What the host would receive" style={{ font: '12px monospace' }}>{log.map((line, index) => <li key={`${index}:${line}`}>{line}</li>)}</ol>
    <AskUserDialog key={pending.map((item) => item.question_id).join(',')} client={client} enabled onOpenLink={(url) => say(`open link  ${url}`)} />
  </div>;
}

createRoot(document.getElementById('root')!).render(<StrictMode><Fixture /></StrictMode>);
