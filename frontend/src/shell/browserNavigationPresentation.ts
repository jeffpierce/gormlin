import type { BrowserNavigationReceiptSummary } from './transcriptModel';

export interface BrowserNavigationPresentation {
  readonly status: 'failed' | 'unknown';
  readonly detail: string;
  readonly stateWord: string;
}

export function browserNavigationPresentation(receipt: BrowserNavigationReceiptSummary): BrowserNavigationPresentation {
  if (receipt.outcome === 'rejected') {
    return { status: 'failed', detail: 'Navigation request rejected.', stateWord: 'rejected' };
  }
  if (receipt.outcome === 'effect_uncertain') {
    return { status: 'unknown', detail: 'Navigation effect is uncertain; page completion is unconfirmed.', stateWord: 'effect uncertain' };
  }
  return { status: 'unknown', detail: 'Sent; page completion is unconfirmed.', stateWord: 'sent; page unconfirmed' };
}
