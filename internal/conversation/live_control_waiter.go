package conversation

import (
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func marshalWaiter(waiter *seam.JobWaiterTarget) (any, error) {
	if waiter == nil {
		return nil, nil
	}
	body, err := json.Marshal(waiter)
	return string(body), err
}

func decodeWaiter(raw sql.NullString) (*seam.JobWaiterTarget, error) {
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	var waiter seam.JobWaiterTarget
	if err := json.Unmarshal([]byte(raw.String), &waiter); err != nil {
		return nil, err
	}
	return &waiter, nil
}

func sameWaiter(a, b *seam.JobWaiterTarget) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
