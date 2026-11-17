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
    <div className="dagJobs__detailsHeader"><h3 id="dag-log-export-heading">TRANSITION LOG EXPORT</h3></div>
    <p>Save this run's full transition log to a file.</p>
    {receipt ? <dl className="dagJobs__facts"><div><dt>Entries</dt><dd>{receipt.entry_count}</dd></div></dl> : null}
    {receipt ? <label className="dagJobs__logPath">Saved log file<input readOnly value={receipt.path} aria-label="Saved transition log file path" /></label> : null}
    {issue ? <p className="dagJobs__error" role="status">{issue}</p> : null}
    <p className="dagJobs__status" role="status">{exportState.notice}</p>
    {exportState.error ? <p className="dagJobs__error" role="alert"><CodedMessage text={exportState.error} /></p> : null}
    <div className="dagJobs__actions"><button type="button" onClick={exportState.exportLog} disabled={exportState.busy}>Export transition log</button>{exportState.canRetry ? <button type="button" onClick={exportState.retryExport} disabled={exportState.busy}>Retry last export</button> : null}{receipt ? <button type="button" onClick={exportState.copyPath}>Copy log path</button> : null}</div>
  </section>;
}
