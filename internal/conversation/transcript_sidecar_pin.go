package conversation

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"sort"
	"strconv"
)

type transcriptSidecarPin struct {
	file, data *os.File
	manifest   transcriptSidecarManifest
}

var _ transcriptIndexPin = (*transcriptSidecarPin)(nil)

func (p *transcriptSidecarPin) Metadata() transcriptIndexSnapshot { return p.manifest.Snapshot }

func (p *transcriptSidecarPin) Close() error {
	return errors.Join(p.file.Close(), p.data.Close())
}

func (p *transcriptSidecarPin) pages(report *transcriptIndexReadReport) transcriptSidecarPages {
	report.TotalEntries = p.manifest.Snapshot.Binding.LastOrdinal
	return transcriptSidecarPages{file: p.data, manifest: &p.manifest, report: report}
}

func (p *transcriptSidecarPin) locator(pages *transcriptSidecarPages, ordinal int) (transcriptIndexLocator, error) {
	if ordinal < 1 || ordinal > p.manifest.Snapshot.Binding.LastOrdinal {
		return transcriptIndexLocator{}, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid entry ordinal"))
	}
	key := sidecarPositionKey(ordinal)
	if pages.positionKey != key {
		page, ok, err := readSidecarValue[[]transcriptIndexPosition](pages, key)
		if err != nil || !ok {
			return transcriptIndexLocator{}, sidecarFailure(transcriptIndexChecksumMismatch, err)
		}
		pages.positionKey, pages.positions = key, page
	}
	page := pages.positions
	index := (ordinal - 1) % sidecarEntriesPerPage
	if index >= len(page) || page[index].Ordinal != ordinal {
		return transcriptIndexLocator{}, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("missing entry position"))
	}
	return transcriptIndexLocator{transcriptIndexPosition: page[index], Binding: p.manifest.Snapshot.Binding}, nil
}

func (p *transcriptSidecarPin) Locate(ctx context.Context, entryID string) (loc transcriptIndexLocator, found bool, report transcriptIndexReadReport, err error) {
	defer func() { p.rememberDamagedPage(err) }()
	if err = ctx.Err(); err != nil {
		return
	}
	pages := p.pages(&report)
	ordinal, ok, err := readSidecarValue[int](&pages, sidecarEntryKey(entryID))
	if err != nil || !ok {
		return loc, false, report, err
	}
	loc, err = p.locator(&pages, ordinal)
	if err == nil && loc.EntryID != entryID {
		err = sidecarFailure(transcriptIndexChecksumMismatch, errors.New("entry index identity mismatch"))
	}
	return loc, err == nil, report, err
}

func (p *transcriptSidecarPin) Iterate(ctx context.Context, query transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (report transcriptIndexReadReport, err error) {
	defer func() { p.rememberDamagedPage(err) }()
	if err = ctx.Err(); err != nil {
		return
	}
	pages := p.pages(&report)
	count := report.TotalEntries
	var posting string
	switch query.Posting {
	case transcriptIndexAll:
	case transcriptIndexByFact, transcriptIndexByKind, transcriptIndexByOperation, transcriptIndexByGeneration, transcriptIndexByMessage,
		transcriptIndexByInboxID, transcriptIndexByInboxSource, transcriptIndexByCommand, transcriptIndexByEvidence:
		key := query.Key
		if query.Posting == transcriptIndexByGeneration {
			key = strconv.FormatInt(query.Generation, 10)
		}
		posting = sidecarPostingKey(query.Posting, key)
		count, _, err = readSidecarValue[int](&pages, posting)
		if err != nil {
			return
		}
	default:
		return report, sidecarFailure(transcriptIndexUnavailable, errors.New("unknown posting type"))
	}
	if count < 0 || count > report.TotalEntries {
		return report, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid posting count"))
	}
	lastPage := -1
	var ordinals []int
	ordinalAt := func(position int) (int, error) {
		if posting != "" {
			number := position / sidecarEntriesPerPage
			if lastPage != number {
				page, _, err := readSidecarValue[[]int](&pages, posting+strconv.Itoa(number))
				if err != nil {
					return 0, err
				}
				ordinals = page
				lastPage = number
			}
			index := position % sidecarEntriesPerPage
			if index >= len(ordinals) || ordinals[index] < 1 || ordinals[index] > report.TotalEntries {
				return 0, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("missing posting ordinal"))
			}
			return ordinals[index], nil
		}
		return position + 1, nil
	}
	cut := func(ordinal int) (int, error) {
		if posting == "" {
			return min(count, max(0, ordinal-1)), nil
		}
		var lookupErr error
		index := sort.Search(count, func(i int) bool {
			if lookupErr != nil {
				return true
			}
			value, err := ordinalAt(i)
			lookupErr = err
			return value >= ordinal
		})
		return index, lookupErr
	}
	lo, hi := 0, count
	if query.AfterOrdinal >= report.TotalEntries {
		return report, nil
	}
	if query.AfterOrdinal > 0 {
		lo, err = cut(query.AfterOrdinal + 1)
		if err != nil {
			return
		}
	}
	if query.BeforeOrdinal != 0 {
		hi, err = cut(query.BeforeOrdinal)
		if err != nil {
			return
		}
	}
	for i := range max(0, hi-lo) {
		if err = ctx.Err(); err != nil {
			return
		}
		position := lo + i
		if query.NewestFirst {
			position = hi - 1 - i
		}
		ordinal, lookupErr := ordinalAt(position)
		if lookupErr != nil {
			return report, lookupErr
		}
		loc, lookupErr := p.locator(&pages, ordinal)
		if lookupErr != nil {
			return report, lookupErr
		}
		report.SelectedEntries++
		more, visitErr := visit(loc)
		if visitErr != nil || !more || query.Limit > 0 && report.SelectedEntries >= query.Limit {
			return report, visitErr
		}
	}
	return
}

func (p *transcriptSidecarPin) ReadLine(ctx context.Context, loc transcriptIndexLocator) (line transcriptFileLine, report transcriptIndexReadReport, err error) {
	defer func() { p.rememberDamagedPage(err) }()
	if err = ctx.Err(); err != nil {
		return
	}
	pages := p.pages(&report)
	if loc.Binding != p.manifest.Snapshot.Binding || loc.Size <= 0 || loc.Offset < 0 ||
		loc.Offset > loc.Binding.PrefixBytes-loc.Size || int64(int(loc.Size)) != loc.Size {
		return line, report, sidecarFailure(transcriptIndexSnapshotChanged, errors.New("locator is outside the pinned cut"))
	}
	expected, err := p.locator(&pages, loc.Ordinal)
	if err != nil {
		return line, report, err
	}
	if expected.EntryID != loc.EntryID || expected.Offset != loc.Offset || expected.Size != loc.Size ||
		expected.Kind != loc.Kind || expected.SHA256 != loc.SHA256 {
		return line, report, sidecarFailure(transcriptIndexSnapshotChanged, errors.New("locator does not match its ordinal"))
	}
	raw := make([]byte, loc.Size)
	n, err := p.file.ReadAt(raw, loc.Offset)
	report.TranscriptBytesRead = int64(n)
	if err != nil {
		return line, report, sidecarFailure(transcriptIndexEvidenceUnreadable, err)
	}
	report.TranscriptBytesDecoded = loc.Size
	complete, err := decodeTranscriptIndexLine(loc.Binding.Identity, loc.Offset, loc.Ordinal, raw)
	if err != nil {
		return line, report, err
	}
	report.LinesDecoded = 1
	if complete.Position.SHA256 != loc.SHA256 || complete.Position.EntryID != loc.EntryID || complete.Position.Kind != loc.Kind {
		return line, report, sidecarFailure(transcriptIndexSnapshotChanged, errors.New("line differs from the pinned index"))
	}
	report.SelectedEntries = 1
	return complete.Line, report, nil
}

func (p *transcriptSidecarPin) ReadSectionPage(ctx context.Context, section transcriptIndexSection, key string) (raw []byte, report transcriptIndexReadReport, err error) {
	defer func() { p.rememberDamagedPage(err) }()
	if err = ctx.Err(); err != nil {
		return
	}
	for _, ref := range p.manifest.Sections {
		if ref.Section != section {
			continue
		}
		pages := p.pages(&report)
		raw, found, err := pages.raw(sidecarSectionKey(section, key))
		if err != nil {
			return nil, report, err
		}
		if key == "" && (!found || int64(len(raw)) != ref.Root.Size || sha256.Sum256(raw) != ref.Root.SHA256) {
			return nil, report, sidecarFailure(transcriptIndexChecksumMismatch, errors.New("section root differs from checkpoint"))
		}
		return raw, report, nil
	}
	return nil, report, sidecarFailure(transcriptIndexUnavailable, errors.New("section absent from checkpoint"))
}
