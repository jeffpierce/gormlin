import { Fragment, type ReactElement } from 'react';
import { reasonText } from '../control-plane/reasonText';

const OUTPUT_COVERAGE_REASONS: Readonly<Record<string, string>> = {
  queue_overflow: 'Some output was dropped because the output buffer filled.',
  job_quota: 'Some output was dropped because this job reached its output limit.',
  global_quota: 'Some output was dropped because the shared output limit was reached.',
  publication_failed: 'Some output could not be recorded.',
  publication_unconfirmed: 'The host could not confirm whether some output was saved. Output after the confirmed portion is unknown; reload the output view to check again.',
  invalid_source: 'Some output was dropped because its source was not recognized.',
  unobserved_tail: 'The end of the output has not been fully observed.',
};

export function JobOutputCoverageReasons({ reasons }: { readonly reasons: readonly string[] }): ReactElement | null {
  if (reasons.length === 0) return null;
  return <p className="jobs__tail" role="status" aria-live="polite">Output coverage: {reasons.map((reason, index) => <Fragment key={`${reason}-${index}`}><span>{OUTPUT_COVERAGE_REASONS[reason] ?? reasonText(reason)}</span>{index + 1 < reasons.length ? ' ' : null}</Fragment>)}</p>;
}
