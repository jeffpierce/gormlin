/** What a Stop, Cancel or Retry answered, in plain words. A repeat is a success: pressing Stop on work that is already
 * stopping or stopped says so; it is never an error. */
const WORDS: Readonly<Record<string, string>> = {
  stopping: 'Stopping',
  stop_requested: 'Stopping',
  cancel_requested: 'Stopping',
  cancelled: 'Stopped',
  already_stopping: 'Already stopping',
  already_cancelling: 'Already stopping',
  already_terminal: 'Already stopped',
  already_ended: 'Already stopped',
  already_ruled: 'Already ruled on',
  withdrawn: 'Withdrawn by a correction to the worker',
  retry_queued: 'Retry queued',
  retried: 'Retry started',
  created: 'Run created',
};

export function controlDispositionText(disposition: string): string {
  const known = WORDS[disposition];
  if (known) return known;
  const words = disposition.replace(/[_-]+/g, ' ').trim();
  return words ? words[0]!.toUpperCase() + words.slice(1) : 'Done';
}
