package conversation

import "testing"

// Every state change of a policy hold or its ruling raises the park signal the
// host's recovery waits on; nothing raises it otherwise.
func TestPolicyParkStateChangesRaiseTheParkSignal(t *testing.T) {
	changes := (&Store{}).SubscribePolicyParks()
	defer changes.Close()
	select {
	case <-changes.C():
		t.Fatal("the park signal was raised before anything changed")
	default:
	}
	hold := &policyHold{id: "park-1", operation: "op-1", state: "parked"}
	hold.touch("ready")
	select {
	case <-changes.C():
	default:
		t.Fatal("a hold that became ready did not raise the park signal")
	}
	ruling := &policyRuling{}
	ruling.touch("ready", "")
	select {
	case <-changes.C():
	default:
		t.Fatal("a ruling that changed state did not raise the park signal")
	}
}
