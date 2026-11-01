package conversation

// PolicyRulingsPending counts the policy-hold rulings that wait for the
// operator's answer right now.
func PolicyRulingsPending() int {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	pending := 0
	for _, g := range policyHolds.rulings {
		if g.receipt.State == "pending" {
			pending++
		}
	}
	for _, h := range policyHolds.holds {
		if h.state == "parked" {
			pending++
		}
	}
	return pending
}
