package seam

// DefaultGeneralTemperature is the shipped Admin › General temperature
// (internal/config seeds it). Ollama treats exactly this value as "not chosen"
// and leaves each model's own sampling default in place
// (internal/provider/ollama/request_plan.go); Admin's help text says so.
const DefaultGeneralTemperature = 1.0
