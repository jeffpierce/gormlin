import { renderToStaticMarkup } from 'react-dom/server';
import { CreateForm } from '../../src/dag/DAGRuns';
import type { DAGCreateCommand } from '../../src/bridge/generated/dag.gen';

export function renderCreateHold() {
  const payload = { conversation_id: 'parent', expected_head_id: 'head', attachment_id: 'attachment', attachment_revision: 1 } as DAGCreateCommand;
  return renderToStaticMarkup(<CreateForm draft={{ title: '', parent_route_model: null, tasks: [] }} config={null} choices={[]} choiceBusy={false}
    choiceError={null} ready={null} busy={null} configBusy={false} retained={{ kind: 'create', contextKey: 'scope', payload }} contextKey="scope"
    onRefreshChoices={() => {}} onChange={() => {}} onTask={() => {}} onRemove={() => {}} onSubmit={() => {}} onRetry={() => {}} />);
}
