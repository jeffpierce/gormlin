package conversation

import "time"

// catalogTimestampSortKey pads RFC3339Nano timestamps to nine fractional
// digits so they sort lexically.
func catalogTimestampSortKey(raw string) (string, error) {
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return "", err
	}
	return parsed.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
}
