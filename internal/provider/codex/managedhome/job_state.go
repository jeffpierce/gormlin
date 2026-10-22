package managedhome

type jobState string

const (
	jobAbsent  jobState = "absent"
	jobEmpty   jobState = "empty"
	jobActive  jobState = "active"
	jobUnknown jobState = "unknown"
)
