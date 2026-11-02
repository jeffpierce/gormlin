let consumedReceiptID = '';

export function consumeBrowserKeyboardReceipt(receiptID: string): boolean {
  if (receiptID === '' || receiptID === consumedReceiptID) return false;
  consumedReceiptID = receiptID;
  return true;
}
