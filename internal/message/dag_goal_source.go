package message

import "github.com/jeffpierce/gormlin/internal/seam"

// SetDAGGoalSourceReader installs the already-composed Jobs authority before
// normal work execution (including recovered work) is started.
func (a *Authority) SetDAGGoalSourceReader(reader seam.DAGGoalSourceReader) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dagGoalSources = reader
}

func (a *Authority) dagGoalSourceReader() seam.DAGGoalSourceReader {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dagGoalSources
}
