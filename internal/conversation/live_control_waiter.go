package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func sameWaiter(a, b *seam.JobWaiterTarget) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
