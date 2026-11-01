import type { BrowserNavigationReceiptSummary } from './transcriptModel';

export interface BrowserNavigationPresentation {
  readonly status: 'failed' | 'unknown';
  readonly detail: string;
  readonly stateWord: string;
}

export function browserNavigationPresentation(receipt: BrowserNavigationReceiptSummary): BrowserNavigationPresentation {
  if (receipt.outcome === 'rejected') {
    return { status: 'failed', detail: 'Navigation request rejected.', stateWord: 'failed' };
  }
  if (receipt.outcome === 'effect_interrupted') {
    return { status: 'unknown', detail: 'Navigation effect was interrupted; page completion is unconfirmed.', stateWord: 'unknown' };
  }
  return { status: 'unknown', detail: 'Sent · page load not confirmed.', stateWord: 'unknown' };
}
