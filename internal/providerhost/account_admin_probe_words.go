package providerhost

import "github.com/jeffpierce/gormlin/internal/provider/compatinfo"

// probeStepWords names a compatinfo probe step for the operator.
var probeStepWords = map[string]string{
	"model_listing": "the model list request",
	"chat_stream":   "the test chat",
}

// probeAbortWords words the causes that stop a probe (compatinfo abort).
var probeAbortWords = map[string]string{
	compatinfo.CauseCredentialRejected: "the host rejected this account's key",
	compatinfo.CauseCredentialMissing:  "Gormlin could not read this account's stored key",
	compatinfo.CauseCancelled:          "the probe was cancelled",
	compatinfo.CauseTimeout:            "the host did not answer in time",
}

// probeFailureMessage says where an aborted probe stopped and why. The last
// recorded step is the one that stopped it.
func probeFailureMessage(steps []compatinfo.ProbeStep, cause string) string {
	step := "the probe"
	if n := len(steps); n > 0 {
		if words, ok := probeStepWords[steps[n-1].Name]; ok {
			step = words
		}
	}
	words, ok := probeAbortWords[cause]
	if !ok {
		words = "the host refused it (" + cause + ")"
	}
	return "The probe stopped at " + step + ": " + words + ". Nothing was saved."
}
