package managedhome

// A historical affinity can alias its adopted directory. Physical lock/job and
// queue ownership use that actual directory identity, while the saved receipt
// and Affinity remain unchanged for exact historical session lookup.
func (h *Home) storageID() string {
	if h == nil {
		return ""
	}
	if !h.manifestAffinity.IsZero() {
		return h.manifestAffinity.HomeID
	}
	return h.affinity.HomeID
}
