package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each function below is something conv-native needs from code it does not own.
// Until the owning leaf supplies it, it fails loudly at the point of cause. The
// join replaces each body with a call into the owner and deletes this file.

func joinNeed(what, owner string) error {
	return fmt.Errorf("conversation: wave B join needed: %s (owner: %s)", what, owner)
}

// completedHeadReceipts returns the completed receipt of every committed head
// of the conversation up to and including upToGeneration, oldest first. The
// receipts are the result lines of the conversation's transcript.
func completedHeadReceipts(_ context.Context, conversationID string, upToGeneration int64) ([]committedHeadReceipt, error) {
	return nil, joinNeed(fmt.Sprintf("completed receipts of %s up to generation %d from transcript result lines", conversationID, upToGeneration), "transcript leaf")
}

// completedHeadReceiptAt returns the completed receipt at one head and how many
// completed receipts the head has (more than one is ambiguous).
func completedHeadReceiptAt(_ context.Context, conversationID, headID string) (committedHeadReceipt, int, error) {
	return committedHeadReceipt{}, 0, joinNeed(fmt.Sprintf("completed receipt of %s at head %s from transcript result lines", conversationID, headID), "transcript leaf")
}

// appendConversationFact appends one fact line (name plus JSON body) to the
// conversation's transcript. The last line of a name wins on read.
func appendConversationFact(_ context.Context, conversationID, name string, _ any) error {
	return joinNeed(fmt.Sprintf("transcript fact line %q for %s", name, conversationID), "transcript leaf")
}

// lastConversationFact decodes the last fact line of a name into v.
func lastConversationFact(_ context.Context, conversationID, name string, _ any) (bool, error) {
	return false, joinNeed(fmt.Sprintf("transcript fact line %q for %s", name, conversationID), "transcript leaf")
}

// completedHeadReceipt returns the completed receipt with the given id when it
// is the completed receipt of that exact head.
func completedHeadReceipt(_ context.Context, conversationID, headID seam.OpaqueID, generation int, receiptID seam.OpaqueID) (seam.Receipt, error) {
	return seam.Receipt{}, joinNeed(fmt.Sprintf("completed receipt %s of %s at head %s generation %d", receiptID, conversationID, headID, generation), "transcript leaf")
}

// activeConfigRevision is the configuration revision the running product holds.
func activeConfigRevision(context.Context) (uint64, error) {
	return 0, joinNeed("active configuration revision", "config owner")
}

// activeDispatchFor reports whether a dispatch is in flight for the conversation.
func activeDispatchFor(_ context.Context, conversationID seam.OpaqueID) (bool, error) {
	return false, joinNeed("in-flight dispatch lookup for "+string(conversationID), "dispatch leaf")
}

// dispatchStateOf reports an operation's dispatch: whether it is active and the
// execution mode it was accepted with. found is false when none was admitted.
func dispatchStateOf(_ context.Context, operationID seam.OpaqueID) (active bool, mode string, found bool, err error) {
	return false, "", false, joinNeed("dispatch state of "+string(operationID), "dispatch leaf")
}

// usageAttemptViews returns the usage attempts of an operation (one attempt
// when attemptID is set) from the usage log.
func usageAttemptViews(_ context.Context, operationID, attemptID seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, joinNeed("usage attempts of "+string(operationID), "usage leaf")
}

// acceptedDispatchOf returns the accepted record of an operation.
func acceptedDispatchOf(_ context.Context, operationID seam.OpaqueID) (seam.Accepted, error) {
	return seam.Accepted{}, joinNeed("accepted dispatch of "+string(operationID), "dispatch leaf")
}

// abandonDispatch marks an operation's dispatch abandoned-unknown and inactive.
func abandonDispatch(_ context.Context, operationID seam.OpaqueID, headID seam.OpaqueID, generation int, _ string) error {
	return joinNeed("abandon dispatch "+string(operationID), "dispatch leaf")
}

// lastLocalGUIRouteModel scans the principal's accepted local-GUI sends, newest
// first, and returns the first complete route-model selection (nil if none).
func lastLocalGUIRouteModel(_ context.Context, principalID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	return nil, joinNeed("last accepted local-GUI route model of principal "+string(principalID), "journal leaf")
}
