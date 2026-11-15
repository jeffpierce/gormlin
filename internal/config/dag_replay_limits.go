package config

import "github.com/jeffpierce/gormlin/internal/seam"

// These limits bound replay admission, not retained data deletion. Lowering a
// limit never discards a saved command; storage refuses further admissions.
const (
	DefaultDAGReplayTotalBytes  int64 = 256 << 20
	DefaultDAGReplayMaxRecords        = 4096
	DefaultDAGReplayPerRunBytes int64 = 32 << 20
	MaxDAGReplayTotalBytes      int64 = 64 << 30
	MaxDAGReplayMaxRecords            = 1_000_000
	MaxDAGReplayPerRunBytes     int64 = 256 << 20
)

func validateDAGReplayLimits(c Config) error {
	if c.DAGReplayTotalBytes < 1 || c.DAGReplayTotalBytes > MaxDAGReplayTotalBytes {
		return &FieldError{Field: "DAGReplayTotalBytes", Reason: "must be between 1 byte and 64 GiB"}
	}
	if c.DAGReplayMaxRecords < 1 || c.DAGReplayMaxRecords > MaxDAGReplayMaxRecords {
		return &FieldError{Field: "DAGReplayMaxRecords", Reason: "must be between 1 and 1000000"}
	}
	if c.DAGReplayPerRunBytes < 1 || c.DAGReplayPerRunBytes > MaxDAGReplayPerRunBytes {
		return &FieldError{Field: "DAGReplayPerRunBytes", Reason: "must be between 1 byte and 256 MiB"}
	}
	return nil
}

func applyDAGReplayGeneral(c Config, p *seam.GeneralPatch) Config {
	if p == nil {
		return c
	}
	if p.DAGReplayTotalBytes != nil {
		c.DAGReplayTotalBytes = *p.DAGReplayTotalBytes
	}
	if p.DAGReplayMaxRecords != nil {
		c.DAGReplayMaxRecords = *p.DAGReplayMaxRecords
	}
	if p.DAGReplayPerRunBytes != nil {
		c.DAGReplayPerRunBytes = *p.DAGReplayPerRunBytes
	}
	return c
}
