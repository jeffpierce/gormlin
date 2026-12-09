package conversation

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

// checkTranscriptTail provides the strict replay check without rebuilding the
// transcript state. Plain JSONL needs one seek and one byte; gzip must stream
// to EOF to verify its trailer and find the decompressed final byte.
func checkTranscriptTail(path, transcript string, completeLines int) (int64, error) {
	file, compressed, err := openTranscriptStream(path)
	if err != nil {
		return 0, fmt.Errorf("open conversation transcript %q: %w", transcript, err)
	}
	defer file.Close()
	var fileSize, bytesRead int64
	var last byte
	if !compressed {
		f := file.(*os.File)
		info, statErr := f.Stat()
		if statErr != nil {
			return 0, statErr
		}
		fileSize = info.Size()
		if fileSize > 0 {
			if _, err = f.Seek(-1, io.SeekEnd); err != nil {
				return 0, err
			}
			var b [1]byte
			if _, err = io.ReadFull(f, b[:]); err != nil {
				return 0, err
			}
			bytesRead = 1
			last = b[0]
		}
	} else {
		w := &tailCounter{}
		if _, err = io.Copy(w, file); err != nil {
			return w.n, fmt.Errorf("read compressed conversation transcript %q: %w", transcript, err)
		}
		fileSize, bytesRead, last = w.n, w.n, w.last
	}
	if fileSize > 0 && last != '\n' {
		return bytesRead, fmt.Errorf("conversation transcript %q has an incomplete final line %d; read-only dump did not repair it: %w",
			transcript, completeLines+1, errors.Join(io.ErrUnexpectedEOF, io.EOF))
	}
	return bytesRead, nil
}

type tailCounter struct {
	n    int64
	last byte
}

func (w *tailCounter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.n += int64(len(p))
		w.last = p[len(p)-1]
	}
	return len(p), nil
}

// A tolerant pin may show pending items for review, but only an exact EOF
// permits treating missing claim evidence as permission to replay.
func requireDeliveryCut(snapshot transcriptIndexSnapshot) error {
	if snapshot.Tail.Cause != "" {
		return &transcriptIndexError{Cause: snapshot.Tail.Cause}
	}
	if snapshot.CapturedEOF != snapshot.Binding.PrefixBytes {
		return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	return nil
}

type deliveryIndexRead struct {
	ctx     context.Context
	pin     transcriptIndexPin
	receipt transcriptIndexReceipt
}

func readDeliveryIndex[T any](ctx context.Context, reader transcriptIndexReader, id, site string, requirement transcriptIndexRequirement, read func(*deliveryIndexRead) (T, error)) (out T, stats transcriptScanStats, err error) {
	start := time.Now()
	opts := transcriptIndexReadOptions{Caller: site, Site: site, Reason: "delivery_evidence", ReadID: rand.Text(), Requirement: requirement}
	pin, report, err := reader.acquireTranscriptIndex(ctx, id, opts)
	r := deliveryIndexRead{ctx: ctx, pin: pin, receipt: transcriptIndexReceipt{
		ReadID: opts.ReadID, Caller: site, Site: site, Reason: opts.Reason, ConversationID: id, transcriptIndexReadReport: report,
	}}
	if inboxIndexCause(err) == transcriptIndexUnavailable {
		return out, stats, errDeliveryIndexUnwired
	}
	var selected T
	if err == nil {
		snapshot := pin.Metadata()
		r.receipt.TranscriptID = snapshot.Binding.Identity.TranscriptID
		r.receipt.SidecarVersion = snapshot.SidecarVersion
		r.receipt.CapturedEOF, r.receipt.PrefixBytes = snapshot.CapturedEOF, snapshot.Binding.PrefixBytes
		r.receipt.TotalEntries = snapshot.Binding.LastOrdinal
		r.receipt.Sidecar = "qualified" // Acquisition owns hit/catch-up/rebuild disposition.
		if requirement == transcriptIndexStrict {
			err = requireDeliveryCut(snapshot)
		}
		if err == nil {
			selected, err = read(&r)
		}
		if closeErr := pin.Close(); closeErr != nil {
			err = errors.Join(err, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: closeErr})
		}
	}
	r.receipt.Elapsed = time.Since(start)
	if r.receipt.Outcome == "" {
		r.receipt.Outcome = "qualified"
	}
	if err != nil {
		r.receipt.Cause = inboxIndexCause(err)
		r.receipt.Outcome = "refused"
	} else {
		out = selected
	}
	if err != nil {
		slog.WarnContext(ctx, transcriptIndexReadMessage, r.receipt.logArgs()...)
	} else {
		slog.DebugContext(ctx, transcriptIndexReadMessage, r.receipt.logArgs()...)
	}
	return out, transcriptScanStats{direction: "index", bytes: r.receipt.TranscriptBytesRead, lines: r.receipt.LinesDecoded}, err
}

func (r *deliveryIndexRead) add(report transcriptIndexReadReport) {
	r.receipt.TranscriptBytesRead += report.TranscriptBytesRead
	r.receipt.TranscriptBytesDecoded += report.TranscriptBytesDecoded
	r.receipt.LinesDecoded += report.LinesDecoded
	r.receipt.MetadataBytesRead += report.MetadataBytesRead
	r.receipt.AnchorBytes += report.AnchorBytes
	r.receipt.SuffixBytes += report.SuffixBytes
	r.receipt.CompressedBytesRead += report.CompressedBytesRead
	r.receipt.ExpandedBytes += report.ExpandedBytes
	r.receipt.StateWait += report.StateWait
	r.receipt.StateHold += report.StateHold
	r.receipt.CommitWait += report.CommitWait
	r.receipt.CommitHold += report.CommitHold
	r.receipt.RebuildWait += report.RebuildWait
}

func readDeliveryPage[T any](r *deliveryIndexRead, section transcriptIndexSection, key string) (T, error) {
	raw, report, err := r.pin.ReadSectionPage(r.ctx, section, key)
	r.add(report)
	return deliveryPage[T](raw, err)
}

func readInboxPage[T any](r *deliveryIndexRead, key string) (T, error) {
	return readDeliveryPage[T](r, transcriptIndexInboxSection, key)
}

func (r *deliveryIndexRead) line(entry string, ordinal int) (transcriptFileLine, error) {
	loc, found, report, err := r.pin.Locate(r.ctx, entry)
	r.add(report)
	if err != nil {
		return transcriptFileLine{}, err
	}
	if !found || ordinal != 0 && loc.Ordinal != ordinal {
		return transcriptFileLine{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("missing delivery evidence at ordinal %d", ordinal)}
	}
	return r.readLine(loc)
}

func (r *deliveryIndexRead) readLine(loc transcriptIndexLocator) (transcriptFileLine, error) {
	line, report, err := r.pin.ReadLine(r.ctx, loc)
	r.add(report)
	return line, err
}

func (r *deliveryIndexRead) iterate(query transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) error {
	report, err := r.pin.Iterate(r.ctx, query, visit)
	r.add(report)
	r.receipt.SelectedEntries += report.SelectedEntries
	return err
}
