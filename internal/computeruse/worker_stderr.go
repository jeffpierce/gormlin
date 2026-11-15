package computeruse

import "fmt"

// Called with workerOutput.mu held. Preserve the first cause and final stack,
// with a bounded, explicitly omitted middle instead of mislabelling a tail.
func (o *workerOutput) acceptStderr(data []byte) {
	const headLimit = maxWorkerStderrBytes / 4
	const tailLimit = maxWorkerStderrBytes - headLimit - 256
	o.stderrCount += len(data)
	n := min(len(data), headLimit-o.stderrHead.Len())
	if n > 0 {
		_, _ = o.stderrHead.Write(data[:n])
		data = data[n:]
	}
	if len(data) > tailLimit {
		data = data[len(data)-tailLimit:]
	}
	combined := append(append([]byte(nil), o.stderr.Bytes()...), data...)
	if len(combined) > tailLimit {
		combined = combined[len(combined)-tailLimit:]
	}
	o.stderr.Reset()
	_, _ = o.stderr.Write(combined)
}
func (o *workerOutput) retainedStderr() []byte {
	result := append([]byte(nil), o.stderrHead.Bytes()...)
	omitted := o.stderrCount - len(result) - o.stderr.Len()
	if omitted > 0 {
		result = append(result, []byte(fmt.Sprintf("\n[... %d stderr bytes omitted; retained head and tail ...]\n", omitted))...)
	}
	return append(result, o.stderr.Bytes()...)
}
