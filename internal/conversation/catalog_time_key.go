package conversation

import "time"

// RFC3339Nano emits variable-width fractions, which are not lexically
// sortable. Conversation timestamps are UTC RFC3339 values, so pad the
// fractional part to nine digits for SQL ordering and cursor comparisons.
const catalogTimestampSortKeySQL = `substr(c.created_at,1,19)||'.'||substr((CASE WHEN substr(c.created_at,20,1)='.' THEN substr(c.created_at,21,instr(substr(c.created_at,20),'Z')-2) ELSE '' END)||'000000000',1,9)||'Z'`

func catalogTimestampSortKey(raw string) (string, error) {
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return "", err
	}
	return parsed.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
}
