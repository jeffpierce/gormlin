package credentialauthority

import "context"

// recordResolution logs a refused resolution. Resolution receipts are not
// stored: the log line is the record.
func (a *Authority) recordResolution(_ context.Context, receipt Receipt) {
	a.noteResolution(receipt)
	a.logReceipt(receipt)
}
