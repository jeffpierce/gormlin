package onboardingkey

import "testing"

func TestDecodeAnthropicCarriesObservedContextLimit(t *testing.T) {
	models, err := decodeAnthropic([]byte(`{"data":[{"type":"model","id":"claude-opus-5-5","display_name":"Claude Opus 5.5","max_input_tokens":1000000,"max_tokens":128000},{"type":"model","id":"claude-old","max_input_tokens":null}]}`))
	if err != nil || len(models) != 2 {
		t.Fatalf("models=%v err=%v", models, err)
	}
	if models[0].InputTokenLimit == nil || *models[0].InputTokenLimit != 1_000_000 ||
		models[0].OutputTokenLimit == nil || *models[0].OutputTokenLimit != 128_000 {
		t.Fatalf("observed limits missing: %+v", models[0])
	}
	if models[1].InputTokenLimit != nil {
		t.Fatalf("null provider limit became a value: %+v", models[1])
	}
}
