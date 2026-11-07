import { CodedMessage } from '../shell/CodedMessage';
import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';

export function DAGJobsArtifactsEvidence({ artifacts }: { readonly artifacts: DAGJobsArtifactsController }) {
  return <>
    {artifacts.error && <p className="dagJobs__error" role="alert"><CodedMessage text={artifacts.error} /></p>}
    {artifacts.loading && !artifacts.snapshot && <p>Reading artifact inventory.</p>}
    <button type="button" disabled={artifacts.loading} onClick={artifacts.refresh}>Refresh artifacts</button>
    {artifacts.snapshot && <details className="dagJobs__technical"><summary>Technical details: artifact inventory</summary><pre className="dagJobs__instructions">{JSON.stringify(artifacts.snapshot, null, 2)}</pre></details>}
    {artifacts.commands.map((record) => <div key={record.command.command_id}>
      <details className="dagJobs__technical"><summary>Technical details: command</summary><pre className="dagJobs__instructions">{JSON.stringify(record, null, 2)}</pre></details>
      {record.error && <p className="dagJobs__error" role="alert"><CodedMessage text={record.error} /></p>}
      <button type="button" disabled={record.pending} onClick={() => artifacts.retry(record)}>Retry exact command</button>
    </div>)}
  </>;
}
