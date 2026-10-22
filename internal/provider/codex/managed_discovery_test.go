package codex

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func TestManagedDiscoveryMapsProviderEffortFactsWithoutInference(t *testing.T) {
	model := appserver.Model{DefaultReasoningEffort: "native-default-v2", SupportedReasoningEfforts: []appserver.ReasoningEffortOption{
		{ReasoningEffort: "low"}, {ReasoningEffort: "new-native-token"},
	}}
	capabilities := codexModelCapabilities(model)
	if capabilities == nil || capabilities.Effort == nil || capabilities.Effort.Default != "native-default-v2" ||
		capabilities.Effort.Supported != nil || len(capabilities.Effort.Levels) != 2 ||
		capabilities.Effort.Levels["new-native-token"].Supported == nil || !*capabilities.Effort.Levels["new-native-token"].Supported {
		t.Fatalf("managed Codex effort facts were lost, aliased, or inferred: %+v", capabilities)
	}
}
