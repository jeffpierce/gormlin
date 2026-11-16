import { CodedMessage } from '../shell/CodedMessage';
import type { ArtifactCommandRecord, DAGJobsArtifactsController } from './useDAGJobsArtifacts';

/** What a failed artifact command was trying to do, in the operator's words. */
const commandText = (record: ArtifactCommandRecord): string => record.kind === 'capture'
  ? 'Capturing the run as one change failed'
  : record.kind === 'revert' ? 'Reverting a change failed'
    : record.command.action === 'diff' ? 'Opening a file diff failed' : 'Opening a file failed';

/** Every failed artifact command (or only the named kinds) with its Retry; succeeded commands are not kept. */
export function ArtifactCommandFailures({ artifacts, kinds }: { readonly artifacts: DAGJobsArtifactsController; readonly kinds?: readonly ArtifactCommandRecord['kind'][] }) {
  const failed = artifacts.commands.filter((record) => record.error !== '' && (kinds === undefined || kinds.includes(record.kind)));
  return <>{failed.map((record) => <p className="dagJobs__error" role="alert" key={record.command.command_id}>
    {commandText(record)}: <CodedMessage text={record.error} />{' '}
    <button type="button" disabled={record.pending} onClick={() => artifacts.retry(record)}>Retry</button>
  </p>)}</>;
}

/** The artifact read's error, a Refresh, and the failed artifact commands, inside Board's Run history disclosure. */
export function DAGJobsArtifactsEvidence({ artifacts }: { readonly artifacts: DAGJobsArtifactsController }) {
  return <>
    {artifacts.error && <p className="dagJobs__error" role="alert">{artifacts.snapshot ? 'Artifact refresh failed; the previous observation may be stale. ' : 'Artifact read failed. '}<CodedMessage text={artifacts.error} /></p>}
    {artifacts.loading && !artifacts.snapshot && <p>Reading this run’s artifacts…</p>}
    <button type="button" disabled={artifacts.loading} onClick={artifacts.refresh}>Refresh artifacts</button>
    <ArtifactCommandFailures artifacts={artifacts} />
  </>;
}
