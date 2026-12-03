package palace

// similarity_persist_codec.go — Gormlin-native. The saved copy's bytes
// (similarity_persist.go): magic, a JSON header (database, cohort, policy,
// generation), then per eligible source its id, its vector fingerprint and its
// raw top-K as (target, score bits) pairs, then a SHA-256 of everything
// before it. Scores are stored as their exact float64 bits.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"time"
)

const similaritySavedMagic = "GSIMPRJ1"

type similaritySavedHeader struct {
	Version           int     `json:"version"`
	Database          string  `json:"database"`
	Model             string  `json:"model"`
	InputScheme       string  `json:"input_scheme"`
	Dimensions        int     `json:"dimensions"`
	Threshold         float64 `json:"threshold"`
	TopK              int     `json:"top_k"`
	Margin            float64 `json:"margin"`
	RequireReciprocal bool    `json:"require_reciprocal"`
	Sequence          uint64  `json:"generation_sequence"`
	Digest            string  `json:"generation_digest"`
	GraphRevision     uint64  `json:"graph_revision"`
	Sources           int     `json:"sources"`
	SavedAt           string  `json:"saved_at"`
}

type similaritySaved struct {
	header       similaritySavedHeader
	ids          []int64
	fingerprints map[int64]uint64
	raw          map[int64][]similarityCandidate
}

func (s *similaritySaved) cohort() VectorCohort {
	return VectorCohort{Model: s.header.Model, InputScheme: s.header.InputScheme, Dimensions: s.header.Dimensions}
}

func (s *similaritySaved) policy() SimilarityPolicy {
	return SimilarityPolicy{Threshold: s.header.Threshold, TopK: s.header.TopK, Margin: s.header.Margin, RequireReciprocal: s.header.RequireReciprocal}
}

func similarityEncodeSaved(database string, built *similarityBuilt) []byte {
	corpus, cohort, policy := built.corpus, built.builtUnder.Cohort, built.policy
	header, _ := json.Marshal(similaritySavedHeader{Version: 1, Database: database, Model: cohort.Model, InputScheme: cohort.InputScheme,
		Dimensions: cohort.Dimensions, Threshold: policy.Threshold, TopK: policy.TopK, Margin: policy.Margin,
		RequireReciprocal: policy.RequireReciprocal, Sequence: built.generation.Sequence, Digest: built.generation.Digest,
		GraphRevision: built.generation.GraphRevision, Sources: len(corpus.ids), SavedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	var buf bytes.Buffer
	buf.Grow(len(similaritySavedMagic) + 4 + len(header) + len(corpus.ids)*20 + built.stats.Records*16 + sha256.Size)
	buf.WriteString(similaritySavedMagic)
	var word [8]byte
	binary.LittleEndian.PutUint32(word[:4], uint32(len(header)))
	buf.Write(word[:4])
	buf.Write(header)
	for i, id := range corpus.ids {
		binary.LittleEndian.PutUint64(word[:], uint64(id))
		buf.Write(word[:])
		binary.LittleEndian.PutUint64(word[:], similarityVectorFingerprint(corpus.vectors[i]))
		buf.Write(word[:])
		list := built.raw[id]
		binary.LittleEndian.PutUint32(word[:4], uint32(len(list)))
		buf.Write(word[:4])
		for _, c := range list {
			binary.LittleEndian.PutUint64(word[:], uint64(c.target))
			buf.Write(word[:])
			binary.LittleEndian.PutUint64(word[:], math.Float64bits(c.score))
			buf.Write(word[:])
		}
	}
	sum := sha256.Sum256(buf.Bytes())
	buf.Write(sum[:])
	return buf.Bytes()
}

var errSimilaritySavedCorrupt = errors.New("similarity saved copy is truncated or does not match its checksum")

func similarityDecodeSaved(data []byte) (*similaritySaved, error) {
	if len(data) < len(similaritySavedMagic)+4+sha256.Size || string(data[:len(similaritySavedMagic)]) != similaritySavedMagic {
		return nil, errSimilaritySavedCorrupt
	}
	body := data[:len(data)-sha256.Size]
	if sum := sha256.Sum256(body); !bytes.Equal(sum[:], data[len(body):]) {
		return nil, errSimilaritySavedCorrupt
	}
	at := len(similaritySavedMagic)
	headerLen := int(binary.LittleEndian.Uint32(body[at:]))
	at += 4
	if headerLen < 0 || at+headerLen > len(body) {
		return nil, errSimilaritySavedCorrupt
	}
	saved := &similaritySaved{fingerprints: map[int64]uint64{}, raw: map[int64][]similarityCandidate{}}
	if err := json.Unmarshal(body[at:at+headerLen], &saved.header); err != nil || saved.header.Version != 1 {
		return nil, errSimilaritySavedCorrupt
	}
	at += headerLen
	if saved.header.Sources < 0 || saved.header.Sources > (len(body)-at)/20 {
		return nil, errSimilaritySavedCorrupt
	}
	saved.ids = make([]int64, 0, saved.header.Sources)
	for i := 0; i < saved.header.Sources; i++ {
		if at+20 > len(body) {
			return nil, errSimilaritySavedCorrupt
		}
		id := int64(binary.LittleEndian.Uint64(body[at:]))
		saved.ids = append(saved.ids, id)
		saved.fingerprints[id] = binary.LittleEndian.Uint64(body[at+8:])
		count := int(binary.LittleEndian.Uint32(body[at+16:]))
		at += 20
		if count < 0 || count > (len(body)-at)/16 {
			return nil, errSimilaritySavedCorrupt
		}
		if count > 0 {
			list := make([]similarityCandidate, count)
			for k := range list {
				list[k] = similarityCandidate{target: int64(binary.LittleEndian.Uint64(body[at:])),
					score: math.Float64frombits(binary.LittleEndian.Uint64(body[at+8:]))}
				at += 16
			}
			saved.raw[id] = list
		}
	}
	if at != len(body) {
		return nil, errSimilaritySavedCorrupt
	}
	return saved, nil
}
