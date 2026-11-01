package managedhome

type jobState string

const (
	jobAbsent      jobState = "absent"
	jobEmpty       jobState = "empty"
	jobActive      jobState = "active"
	jobFailed      jobState = "failed"
	jobUnsupported jobState = "unsupported"
)
