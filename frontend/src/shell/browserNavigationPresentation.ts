import type { BrowserNavigationReceiptSummary } from './transcriptModel';

export interface BrowserNavigationPresentation {
  readonly status: 'failed' | 'interrupted' | 'accepted';
  readonly detail: string;
  readonly stateWord: string;
}

export function browserNavigationPresentation(receipt: BrowserNavigationReceiptSummary): BrowserNavigationPresentation {
  if (receipt.outcome === 'rejected') {
    return { status: 'failed', detail: 'Navigation request rejected.', stateWord: 'failed' };
  }
  if (receipt.outcome === 'effect_interrupted') {
    return { status: 'interrupted', detail: 'Navigation effect was interrupted; page completion is unconfirmed.', stateWord: 'interrupted' };
  }
  return { status: 'accepted', detail: 'Sent · page load not confirmed.', stateWord: 'accepted' };
}
