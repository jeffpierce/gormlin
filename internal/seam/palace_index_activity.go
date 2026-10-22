package seam

import (
	"context"
	"time"
)

// PalaceIndexActivity is a native Palace maintenance owner observation. It
// deliberately has no conversation or standing-agent identity: index control
// remains on the Palace run authority.
type PalaceIndexActivity struct {
	Database string    `json:"database"`
	RunID    string    `json:"run_id"`
	Attempt  int       `json:"attempt"`
	State    string    `json:"state"`
	Observed time.Time `json:"observed_at"`
}

type PalaceIndexActivitySnapshot struct {
	Runs      []PalaceIndexActivity `json:"runs"`
	Observed  time.Time             `json:"observed_at"`
	Available bool                  `json:"available"`
	Closing   bool                  `json:"closing"`
	Truncated bool                  `json:"truncated"`
}

type PalaceIndexActivityReader interface {
	ReadIndexActivity(context.Context) (PalaceIndexActivitySnapshot, error)
}
