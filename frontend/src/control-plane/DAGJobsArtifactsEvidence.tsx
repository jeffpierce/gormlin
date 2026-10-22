import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';

export function DAGJobsArtifactsEvidence({ artifacts }: { readonly artifacts: DAGJobsArtifactsController }) {
  return <>
    {artifacts.error && <p className="dagJobs__error" role="alert">{artifacts.error}</p>}
    {artifacts.loading && !artifacts.snapshot && <p>Reading artifact inventory.</p>}
    <button type="button" disabled={artifacts.loading} onClick={artifacts.refresh}>Refresh artifacts</button>
    {artifacts.snapshot && <pre className="dagJobs__instructions">{JSON.stringify(artifacts.snapshot, null, 2)}</pre>}
    {artifacts.commands.map((record) => <div key={record.command.command_id}>
      <pre className="dagJobs__instructions">{JSON.stringify(record, null, 2)}</pre>
      {record.error && <p className="dagJobs__error" role="alert">{record.error}</p>}
      <button type="button" disabled={record.pending} onClick={() => artifacts.retry(record)}>Retry exact command</button>
    </div>)}
  </>;
}
