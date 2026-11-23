package jobfiles

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reservedOutput is what a command job's record says it reserved of the output
// quota. It is only read to say, in the log line of a deletion, how much the
// deleted job held: the quota is a disk cap counted from the retained jobs, so
// deleting a job is how it is freed, and nothing in a job's output accounting is
// a reason to keep the job. A body that does not decode reports zero.
func reservedOutput(job Job) (bytes, chunks int64) {
	if job.Kind != "command" {
		return 0, 0
	}
	var body struct {
		Record seam.JobRecord `json:"record"`
	}
	if json.Unmarshal(job.Body, &body) != nil || body.Record.Output == nil {
		return 0, 0
	}
	return max(body.Record.Output.ReservedBytes, 0), max(body.Record.Output.ReservedChunks, 0)
}
