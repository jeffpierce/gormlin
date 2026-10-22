package seam

// HostToolFacesDiagnostics is a live read of the current FaceSet, separate
// from the desired configuration and the startup HostReady snapshot. A boot
// with no composed FaceSet needs a restart before newly enabled faces run.
type HostToolFacesDiagnostics struct {
	Composed bool        `json:"composed"`
	Faces    []FaceState `json:"faces"`
}
