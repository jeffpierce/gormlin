package seam

import "encoding/json"

// ConfigFileInput is host-only input from the watched profile file. It never
// crosses the bridge and is omitted from durable command JSON.
type ConfigFileInput struct {
	Digest string
	Fields []ConfigFileValue
}

type ConfigFileValue struct {
	Key   string
	Value json.RawMessage
	Hash  string
}
