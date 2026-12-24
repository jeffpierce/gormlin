import { CodedMessage } from '../shell/CodedMessage';
import type { ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import { interruptedRetryText } from './stuckRunText';
import { cutOffTasks, stoppedText, useRetryInterrupted, useRunTasks } from './StuckRunCards';

/** Under an interrupted run's row in Recent jobs: what cut it off, and Retry. Nothing here waits on the person; the agent that started the run was told and can retry or close it itself. */
export function BoardCutOffRun({ client, run }: { readonly client: HostClient; readonly run: DAGRunSummary }): ReactElement | null {
  const { tasks } = useRunTasks(client, run);
  const retrying = useRetryInterrupted(client, run.run_id);
  if (!tasks) return null;
  const cut = cutOffTasks(tasks);
  const retry = interruptedRetryText(cut);
  return <div className="boardWork__fileActions"><span>{stoppedText(tasks, retry)}</span>
    {retry && <button type="button" onClick={() => { void retrying.retry(cut); }} disabled={retrying.busy}>{retrying.busy ? 'Retrying…' : retry.label}</button>}
    {retrying.error && <p className="boardSurface__error" role="alert"><CodedMessage text={retrying.error} /></p>}
  </div>;
}
