package palace

import (
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexCoverageFootprint accounts for the state the projection retains, not
// the number of memories in the source View. Slice capacities include unused
// allocated backing slots; cohort strings and both bounded samples are included.
func indexCoverageFootprint(st *indexCoverageState) (int, int64) {
	if st == nil {
		return 0, 0
	}
	entries := len(st.counts.OtherCohorts) + len(st.missingSample) + len(st.legacySample)
	bytes := int64(unsafe.Sizeof(*st)) + int64(cap(st.counts.OtherCohorts))*int64(unsafe.Sizeof(VectorCohortStat{})) +
		int64(cap(st.missingSample)+cap(st.legacySample))*int64(unsafe.Sizeof(int64(0)))
	bytes += int64(len(st.generation.Database) + len(st.generation.Digest))
	bytes += indexCoverageCohortStringBytes(st.builtUnder.Cohort)
	for _, stat := range st.counts.OtherCohorts {
		bytes += indexCoverageCohortStringBytes(stat.Cohort)
	}
	return entries, bytes
}

func indexCoverageCohortStringBytes(cohort VectorCohort) int64 {
	return int64(len(cohort.Model)) + int64(len(cohort.InputScheme)) + int64(len(cohort.ModelDigest))
}

// A temporary map, output slice and wire-reply cohort slice may coexist during
// a build. The per-entry allowance includes map keys, bucket slack and allocator
// overhead; each output and wire cohort struct is accounted separately.
const indexCoverageBuildBytesPerCohort = int64(512)

func indexCoverageBuildWithinBounds(cohorts, sampleEntries, sampleCapacity int, stringBytes int64, availableEntries int, availableBytes int64) bool {
	entries := cohorts + sampleEntries
	bytes := int64(unsafe.Sizeof(indexCoverageState{})) + int64(sampleCapacity)*8 +
		int64(cohorts)*(indexCoverageBuildBytesPerCohort+int64(unsafe.Sizeof(VectorCohortStat{}))+
			int64(unsafe.Sizeof(seam.PalaceIndexCoverageOtherCohort{}))) + stringBytes
	return availableEntries >= 0 && availableBytes >= 0 && entries <= availableEntries && bytes <= availableBytes
}

func indexCoverageBoundFailure() error {
	return projectionUnavailable("The Palace index coverage projection exceeds its retention bound.", CauseProjectionBoundExceeded)
}
