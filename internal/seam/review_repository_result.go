package seam

// ReviewRepositoryResult reports one exact repository effect in a whole-run
// action. No aggregate commit is inferred from one successful repository.
type ReviewRepositoryResult struct {
	LocationID     string                `json:"location_id"`
	Repository     string                `json:"repository"`
	SnapshotDigest string                `json:"snapshot_digest"`
	State          ReviewRepositoryState `json:"state"`
	Commit         string                `json:"commit,omitempty"`
	Ref            string                `json:"ref,omitempty"`
	IndexApplied   bool                  `json:"index_applied"`
	WorkingApplied bool                  `json:"working_applied"`
	OriginalCommit string                `json:"original_commit,omitempty"`
	ObservedHead   string                `json:"observed_head,omitempty"`
	Reason         string                `json:"reason,omitempty"`
}
