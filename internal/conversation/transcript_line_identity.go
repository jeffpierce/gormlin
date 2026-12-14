package conversation

import "fmt"

func operationMessageEntryID(conversationID, operationID string, generation int64, role string) string {
	return digestID(conversationID + "\x00message\x00" + operationID + "\x00" + fmt.Sprint(generation) + "\x00" + role)
}
