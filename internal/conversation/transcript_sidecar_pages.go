package conversation

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
)

type transcriptSidecarDirectory map[string]transcriptSidecarExtent

func sidecarBucket(key string) byte { return sha256.Sum256([]byte(key))[0] }

func loadSidecarBucket(file *os.File, manifest *transcriptSidecarManifest, bucket byte, report *transcriptIndexReadReport) (transcriptSidecarDirectory, error) {
	dir := make(transcriptSidecarDirectory)
	ref := manifest.Buckets[bucket]
	if ref.Size == 0 {
		return dir, nil
	}
	raw, err := readSidecarExtent(file, manifest.DataEnd, ref, report)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &dir); err != nil || dir == nil {
		return nil, sidecarFailure(transcriptIndexChecksumMismatch, err)
	}
	return dir, nil
}

type transcriptSidecarPages struct {
	file        *os.File
	manifest    *transcriptSidecarManifest
	report      *transcriptIndexReadReport
	buckets     [256]transcriptSidecarDirectory
	dirty       map[string]any
	positionKey string
	positions   []transcriptIndexPosition
}

func (p *transcriptSidecarPages) bucket(key string) (transcriptSidecarDirectory, error) {
	n := sidecarBucket(key)
	if p.buckets[n] == nil {
		dir, err := loadSidecarBucket(p.file, p.manifest, n, p.report)
		if err != nil {
			return nil, err
		}
		p.buckets[n] = dir
	}
	return p.buckets[n], nil
}

func (p *transcriptSidecarPages) raw(key string) ([]byte, bool, error) {
	dir, err := p.bucket(key)
	if err != nil {
		return nil, false, err
	}
	ref, ok := dir[key]
	if !ok {
		return nil, false, nil
	}
	raw, err := readSidecarExtent(p.file, p.manifest.DataEnd, ref, p.report)
	return raw, err == nil, err
}

func readSidecarValue[T any](p *transcriptSidecarPages, key string) (T, bool, error) {
	if v, ok := p.dirty[key]; ok {
		return v.(T), true, nil
	}
	var value T
	raw, ok, err := p.raw(key)
	if err == nil && ok {
		if err = json.Unmarshal(raw, &value); err != nil {
			err = sidecarFailure(transcriptIndexChecksumMismatch, err)
		}
	}
	return value, ok, err
}

func (p *transcriptSidecarPages) flush() error {
	var changed [256]bool
	for key, value := range p.dirty {
		dir, err := p.bucket(key)
		if err != nil {
			return err
		}
		raw, ok := value.([]byte)
		if !ok {
			raw, err = json.Marshal(value)
			if err != nil {
				return err
			}
		}
		ref, err := writeSidecarExtent(p.file, &p.manifest.DataEnd, raw)
		if err != nil {
			return err
		}
		dir[key] = ref
		changed[sidecarBucket(key)] = true
	}
	for n, dirty := range changed {
		if !dirty {
			continue
		}
		raw, err := json.Marshal(p.buckets[n])
		if err != nil {
			return err
		}
		ref, err := writeSidecarExtent(p.file, &p.manifest.DataEnd, raw)
		if err != nil {
			return err
		}
		p.manifest.Buckets[n] = ref
	}
	return p.file.Sync()
}

const sidecarEntriesPerPage = 128

func sidecarEntryKey(id string) string { return "id:" + id }
func sidecarPositionKey(ordinal int) string {
	return "entry:" + strconv.Itoa((ordinal-1)/sidecarEntriesPerPage)
}
func sidecarPostingKey(posting transcriptIndexPosting, key string) string {
	return fmt.Sprintf("post:%d:%d:%s:", posting, len(key), key)
}
func sidecarSectionKey(section transcriptIndexSection, key string) string {
	return fmt.Sprintf("section:%d:%s:%s", len(section), section, key)
}

func (p *transcriptSidecarPages) addPosition(pos transcriptIndexPosition) error {
	idKey := sidecarEntryKey(pos.EntryID)
	if _, exists, err := readSidecarValue[int](p, idKey); err != nil {
		return err
	} else if exists {
		return sidecarFailure(transcriptIndexEvidenceUnreadable, fmt.Errorf("duplicate entry at ordinal %d", pos.Ordinal))
	}
	key := sidecarPositionKey(pos.Ordinal)
	page, _, err := readSidecarValue[[]transcriptIndexPosition](p, key)
	if err != nil {
		return err
	}
	if len(page) != (pos.Ordinal-1)%sidecarEntriesPerPage {
		return sidecarFailure(transcriptIndexChecksumMismatch, errors.New("noncontiguous position page"))
	}
	p.dirty[key] = append(page, pos)
	p.dirty[idKey] = pos.Ordinal
	for _, post := range []struct {
		kind transcriptIndexPosting
		key  string
	}{
		{transcriptIndexByKind, pos.Kind}, {transcriptIndexByFact, pos.Fact},
		{transcriptIndexByOperation, pos.OperationID}, {transcriptIndexByMessage, pos.MessageID},
		{transcriptIndexByGeneration, strconv.FormatInt(pos.Generation, 10)},
	} {
		if post.key != "" {
			if err := p.addPosting(sidecarPostingKey(post.kind, post.key), pos.Ordinal); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *transcriptSidecarPages) addPosting(key string, ordinal int) error {
	count, _, err := readSidecarValue[int](p, key)
	if err != nil {
		return err
	}
	pageKey := key + strconv.Itoa(count/sidecarEntriesPerPage)
	page, _, err := readSidecarValue[[]int](p, pageKey)
	if err != nil {
		return err
	}
	if count > 0 && len(page) == 0 && count%sidecarEntriesPerPage == 0 {
		prior, _, err := readSidecarValue[[]int](p, key+strconv.Itoa(count/sidecarEntriesPerPage-1))
		if err != nil {
			return err
		}
		if len(prior) != sidecarEntriesPerPage || prior[len(prior)-1] >= ordinal {
			return sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid posting continuation"))
		}
	}
	if count < 0 || len(page) != count%sidecarEntriesPerPage || len(page) > 0 && page[len(page)-1] >= ordinal {
		return sidecarFailure(transcriptIndexChecksumMismatch, errors.New("invalid posting page"))
	}
	p.dirty[pageKey] = append(page, ordinal)
	p.dirty[key] = count + 1
	return nil
}

type transcriptSidecarSectionPage struct {
	Section transcriptIndexSection
	Version uint32
	Key     string
	Data    []byte
}

type transcriptSidecarPostingDelta struct {
	Posting  transcriptIndexPosting
	Key      string
	Ordinals []int
}

type transcriptSidecarFoldChanges struct {
	Pages    []transcriptSidecarSectionPage
	Postings []transcriptSidecarPostingDelta
}

func (p *transcriptSidecarPages) stageFoldChanges(changes transcriptSidecarFoldChanges) error {
	for _, delta := range changes.Postings {
		if delta.Posting < transcriptIndexByInboxID || delta.Posting > transcriptIndexByEvidence || delta.Key == "" {
			return errors.New("invalid fold posting")
		}
		for _, ordinal := range delta.Ordinals {
			if ordinal < 1 || ordinal > p.manifest.Snapshot.Binding.LastOrdinal {
				return errors.New("fold posting points outside the checkpoint")
			}
			if err := p.addPosting(sidecarPostingKey(delta.Posting, delta.Key), ordinal); err != nil {
				return err
			}
		}
	}
	p.stageSections(changes.Pages)
	return nil
}

func (p *transcriptSidecarPages) stageSections(pages []transcriptSidecarSectionPage) {
	for _, page := range pages {
		key := sidecarSectionKey(page.Section, page.Key)
		p.dirty[key] = page.Data
		if page.Key != "" {
			continue
		}
		ref := transcriptIndexSectionRef{Section: page.Section, Version: page.Version, Root: transcriptIndexPageRef{
			Key: page.Key, Size: int64(len(page.Data)), SHA256: sha256.Sum256(page.Data),
		}}
		for i, old := range p.manifest.Sections {
			if old.Section == ref.Section {
				p.manifest.Sections[i] = ref
				ref = transcriptIndexSectionRef{}
				break
			}
		}
		if ref.Section != "" {
			p.manifest.Sections = append(p.manifest.Sections, ref)
		}
	}
}
