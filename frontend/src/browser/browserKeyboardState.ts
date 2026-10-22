import type { BrowserKeyboardShortcutPayload } from '../bridge/schemas.browser';

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

let consumedReceiptID = '';

export function consumeBrowserKeyboardReceipt(receiptID: string): boolean {
  if (receiptID === '' || receiptID === consumedReceiptID) return false;
  consumedReceiptID = receiptID;
  return true;
}

export function readBrowserKeyboard(value: unknown): BrowserKeyboardShortcutPayload | null {
  if (!record(value) || typeof value.receipt_id !== 'string' || value.receipt_id === ''
    || typeof value.key !== 'string' || typeof value.action !== 'string'
    || typeof value.target_id !== 'string' || !Number.isInteger(value.generation)
    || (value.generation as number) < 0 || typeof value.outcome !== 'string') return null;
  return { receipt_id: value.receipt_id, key: value.key, action: value.action,
    target_id: value.target_id, generation: value.generation as number, outcome: value.outcome,
    error_code: typeof value.error_code === 'string' ? value.error_code : undefined };
}
