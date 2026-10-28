package seam

// MaxJournalPayload is the retention bound for one journal frame payload (8 MiB).
// A stream event larger than this cannot be retained, so a producer that can
// exceed it must turn the oversize content into a named error before emitting.
const MaxJournalPayload = 8 << 20
