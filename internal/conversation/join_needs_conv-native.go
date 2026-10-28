package conversation

import (
	"fmt"
)

// Each function below is something conv-native needs from code it does not own.
// Until the owning leaf supplies it, it fails loudly at the point of cause. The
// join replaces each body with a call into the owner and deletes this file.

func joinNeed(what, owner string) error {
	return fmt.Errorf("conversation: wave B join needed: %s (owner: %s)", what, owner)
}
