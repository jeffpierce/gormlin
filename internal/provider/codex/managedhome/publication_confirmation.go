package managedhome

import "path/filepath"

// Every successful open re-confirms publication, including reconstructed
// Managers after a crash. Visible identity alone cannot prove the preceding
// rename's directory sync completed. This uses no mutable recovery ledger.
// Caller holds account ownership and the selected home lock. Alias metadata
// mutations are also serialized by that account lock.
func (h *Home) confirmPublication() error {
	if err := syncInitializedDirectory(h.path); err != nil {
		return resourceRetry("home_metadata_sync_pending", err)
	}
	logical := filepath.Join(h.manager.root, h.affinity.HomeID)
	if h.affinity.LayoutVersion == 2 && logical != h.path {
		if err := nativeHomeDirectory(logical); err != nil {
			return err
		}
		if err := syncInitializedDirectory(logical); err != nil {
			return resourceRetry("home_alias_sync_pending", err)
		}
	}
	if err := syncInitializedDirectory(h.manager.root); err != nil {
		return resourceRetry("home_publication_sync_pending", err)
	}
	return nil
}
