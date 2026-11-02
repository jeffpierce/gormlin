package seam

// Schema names of the config wire: the page reads and patches the settings,
// reads request targets, and asks for request and elapsed-time summaries.
const (
	SchemaConfigRead        = "gormlin.config.read.v1"
	SchemaConfigApply       = "gormlin.config.apply.v1"
	SchemaPolicySummary     = "gormlin.policy.summary.v1"
	SchemaTimePolicySummary = "gormlin.time_policy.summary.v1"
)
