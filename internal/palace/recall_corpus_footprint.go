package palace

// recall_corpus_footprint.go — Gormlin-native. What one retained recall corpus
// really holds on the heap, derived from the sizes of what it actually built.
//
// c25eb8ffe estimated a corpus as its memories' subject+content+64 bytes: 3.6 MB
// for six warmed databases whose corpora measured ~56 MB of heap
// (w2rank_review2 R5). The corpus owns everything it retains: the pool's
// Memory values with their text, keywords and vectors (the only owner once the
// recall's View is released; recall_corpus_memory_bytes.go), and the maps it
// builds: four fields' term -> document -> count maps, a small inner map per
// distinct term, the document-frequency and length maps, the pool map, the
// anchor index, and the weak mark of its engine (recall_corpus_mark.go). Each
// map's cost is computed from Go's swiss-table layout (a 48-byte header, groups
// of 8 slots with an 8-byte control word, 7/8 load, tables of at most 1024
// slots, elements over 128 bytes stored out of line) and every allocation is
// rounded to the allocator's size class. recall_corpus_footprint_test.go checks
// the result against the heap freed when a corpus built the way production
// builds it is dropped.

import "unsafe"

const (
	goMapHeaderBytes   = 48
	goMapGroupSlots    = 8
	goMapMaxTableSlots = 1024
	goMapTableBytes    = 32
	goMapIndirectOver  = 128
	goStringHeader     = int64(unsafe.Sizeof(""))
	goSliceHeader      = int64(unsafe.Sizeof([]int64(nil)))
	memoryValueBytes   = int64(unsafe.Sizeof(Memory{}))
)

// recallCorpusSize is a corpus's whole heap (owned) and, within it, the pool's
// memory text and vectors.
type recallCorpusSize struct {
	owned, text, vectors int64
}

func recallCorpusBytes(corpus *recallCorpus) int64 { return measureRecallCorpus(corpus).owned }

func measureRecallCorpus(corpus *recallCorpus) recallCorpusSize {
	var size recallCorpusSize
	if corpus == nil {
		return size
	}
	size = recallPoolSize(corpus.pool)
	size.owned += recallClaimsBytes(corpus) + corpus.source.bytes()
	if stats := corpus.stats; stats != nil {
		size.owned += goAllocBytes(int64(unsafe.Sizeof(*stats)))
		size.owned += goMapBytes(len(stats.DocumentIDs), 8, 0) + goMapBytes(len(stats.Fields), goStringHeader, 8)
		for _, field := range stats.Fields {
			size.owned += goAllocBytes(int64(unsafe.Sizeof(*field)))
			size.owned += goMapBytes(len(field.TermFrequency), goStringHeader, 8)
			size.owned += goMapBytes(len(field.DocumentFrequency), goStringHeader, 8)
			size.owned += goMapBytes(len(field.DocumentLengths), 8, 8)
			for term, byDocument := range field.TermFrequency {
				// The term map keeps its first token's string and the document
				// frequency map its last (a string key is rewritten on store).
				size.owned += 2*goAllocBytes(int64(len(term))) + goMapBytes(len(byDocument), 8, 8)
			}
		}
	}
	if anchors := corpus.anchors; anchors != nil {
		anchorSize := int64(unsafe.Sizeof(Anchor{}))
		size.owned += goAllocBytes(int64(unsafe.Sizeof(*anchors)))
		size.owned += goMapBytes(len(anchors.Forward), 8, goSliceHeader)
		for _, list := range anchors.Forward {
			size.owned += goAllocBytes(int64(cap(list)) * anchorSize)
			for _, anchor := range list {
				size.owned += goAllocBytes(int64(len(anchor.Normalized)))
			}
		}
		size.owned += goIDListMapBytes(anchors.Reverse)
		size.owned += goMapBytes(len(anchors.ByKind), goStringHeader, 8)
		for _, byNormalized := range anchors.ByKind {
			size.owned += goIDListMapBytes(byNormalized)
		}
	}
	return size
}

// recallPoolSize is the pool's share of a corpus: the map and every Memory's
// text, vectors and other fields.
func recallPoolSize(pool map[int64]Memory) recallCorpusSize {
	size := recallCorpusSize{owned: goMapBytes(len(pool), 8, memoryValueBytes)}
	for _, memory := range pool {
		size = size.plus(memory, 1)
	}
	return size
}

// plus adds (sign 1) or removes (sign -1) one Memory's heap from size.
func (size recallCorpusSize) plus(memory Memory, sign int64) recallCorpusSize {
	text, vectors, other := memoryHeapBytes(memory)
	size.text, size.vectors = size.text+sign*text, size.vectors+sign*vectors
	size.owned += sign * (text + vectors + other)
	return size
}

func recallClaimsBytes(corpus *recallCorpus) int64 {
	edgeSize := int64(unsafe.Sizeof(ClassedSemanticEdge{}))
	return goAllocBytes(int64(cap(corpus.authorityClaims))*edgeSize) + goAllocBytes(int64(cap(corpus.graphClaims))*edgeSize)
}

// goIDListMapBytes is a map[string][]int64 whose keys share another map's
// strings: the map plus each list's backing array.
func goIDListMapBytes(m map[string][]int64) int64 {
	n := goMapBytes(len(m), goStringHeader, goSliceHeader)
	for _, ids := range m {
		n += goAllocBytes(int64(cap(ids)) * 8)
	}
	return n
}

// goMapBytes is the heap of a swiss-table map with n entries grown by
// insertion (or sized by a hint of n): header, directory, tables and groups,
// plus one out-of-line allocation per entry for a key or element over 128 bytes.
func goMapBytes(n int, keyBytes, elemBytes int64) int64 {
	if n == 0 {
		return goMapHeaderBytes
	}
	perEntry := int64(0)
	if keyBytes > goMapIndirectOver {
		perEntry += goAllocBytes(keyBytes)
		keyBytes = 8
	}
	if elemBytes > goMapIndirectOver {
		perEntry += goAllocBytes(elemBytes)
		elemBytes = 8
	}
	slot := (keyBytes + elemBytes + 7) &^ 7
	group := 8 + goMapGroupSlots*slot
	total := int64(goMapHeaderBytes) + int64(n)*perEntry
	if n <= goMapGroupSlots {
		return total + goAllocBytes(group)
	}
	slots := 16
	for slots*7/8 < n && slots < goMapMaxTableSlots {
		slots *= 2
	}
	tables := 1
	for tables*goMapMaxTableSlots*7/8 < n {
		tables *= 2
	}
	if tables > 1 {
		slots = goMapMaxTableSlots
	}
	perTable := goAllocBytes(goMapTableBytes) + goAllocBytes(int64(slots/goMapGroupSlots)*group)
	return total + goAllocBytes(int64(tables)*8) + int64(tables)*perTable
}

// goAllocBytes rounds one allocation up to the Go allocator's size class.
func goAllocBytes(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if n > 32768 {
		return (n + 8191) &^ 8191
	}
	for _, class := range goSizeClasses {
		if n <= class {
			return class
		}
	}
	return n
}

var goSizeClasses = [...]int64{8, 16, 24, 32, 48, 64, 80, 96, 112, 128, 144, 160, 176, 192, 208, 224, 240, 256,
	288, 320, 352, 384, 416, 448, 480, 512, 576, 640, 704, 768, 896, 1024, 1152, 1280, 1408, 1536, 1792, 2048,
	2304, 2688, 3072, 3200, 3456, 4096, 4864, 5376, 6144, 6528, 6784, 6912, 8192, 9472, 9728, 10240, 10880,
	12288, 13568, 14336, 16384, 18432, 19072, 20480, 21760, 24576, 27264, 28672, 32768}
