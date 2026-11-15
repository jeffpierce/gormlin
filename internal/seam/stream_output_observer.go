package seam

// StreamToolArgumentObserver is an optional, in-process estimate hook on a
// StreamSink. It records accepted provider argument bytes that are not emitted
// as stream events. A negative delta replaces bytes already counted from a
// placeholder; it does not represent provider-reported usage or expose input.
type StreamToolArgumentObserver interface {
	ObserveStreamToolArgumentBytes(delta int64)
}
