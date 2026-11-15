import { CodedMessage } from '../shell/CodedMessage';
import type { ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGRunSnapshot } from '../bridge/generated/dag.gen';
import { useDAGLogExport } from './useDAGLogExport';

export function DAGLogExport({ client, run }: { readonly client: HostClient; readonly run: DAGRunSnapshot }): ReactElement {
  const exportState = useDAGLogExport(client, run);
  const issue = (run as DAGRunSnapshot & { readonly log_export_issue?: string }).log_export_issue;
  const receipt = issue ? null : exportState.receipt;
  return <section className="dagJobs__logExport" aria-labelledby="dag-log-export-heading">
    <div className="dagJobs__detailsHeader"><h3 id="dag-log-export-heading">TRANSITION LOG EXPORT</h3><span>{receipt ? `revision ${receipt.run_revision}` : issue ? 'Publication unread' : 'No publication observed'}</span></div>
    <p>Publish the retained transition log for revision {run.revision}. The visible log is a bounded view; the export uses the host's retained evidence.</p>
    {receipt ? <dl className="dagJobs__facts"><div><dt>Entries</dt><dd>{receipt.entry_count}</dd></div><div><dt>Sequences</dt><dd>{receipt.entry_count === 0 ? 'none' : `${receipt.first_sequence} to ${receipt.last_sequence}`}</dd></div><div><dt>Pruned through</dt><dd>{receipt.pruned_through}</dd></div><div><dt>Digest</dt><dd className="dagJobs__mono">{receipt.digest}</dd></div></dl> : null}
    {receipt ? <label className="dagJobs__logPath">Recorded published file path<input readOnly value={receipt.path} aria-label="Recorded published transition log file path" /></label> : null}
    {issue ? <p className="dagJobs__error" role="status">{issue}</p> : null}
    <p className="dagJobs__status" role="status">{exportState.notice}</p>
    {receipt && receipt.pruned_through > 0 ? <p>Earlier transitions through sequence {receipt.pruned_through} are not retained in this export.</p> : null}
    {exportState.error ? <p className="dagJobs__error" role="alert"><CodedMessage text={exportState.error} /></p> : null}
    <div className="dagJobs__actions"><button type="button" onClick={exportState.exportLog} disabled={exportState.busy}>Export transition log</button>{exportState.canRetry ? <button type="button" onClick={exportState.retryExport} disabled={exportState.busy}>Retry last export</button> : null}{receipt ? <button type="button" onClick={exportState.copyPath}>Copy log path</button> : null}</div>
  </section>;
}
