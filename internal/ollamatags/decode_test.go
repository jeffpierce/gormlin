package ollamatags

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDecodeCompleteInventory(t *testing.T) {
	models, err := Decode([]byte(`{"models":[{"name":"gpt-oss:120b-cloud","remote_model":"gpt-oss:120b","remote_host":"https://ollama.com"},{"name":"local:latest","model":"local:latest"}]}`))
	if err != nil || len(models) != 2 {
		t.Fatalf("decode = %v, %v", models, err)
	}
	if models[0].ID() != "gpt-oss:120b-cloud" || models[0].RemoteHost != "https://ollama.com" || models[1].ID() != "local:latest" {
		t.Fatalf("decoded coordinates = %+v", models)
	}
	if empty, err := Decode([]byte(`{"models":[]}`)); err != nil || len(empty) != 0 {
		t.Fatalf("observed empty inventory = %v, %v", empty, err)
	}
}

func TestDecodeShowPreservesTypedThinkingValuesAndDefault(t *testing.T) {
	facts, err := DecodeShow([]byte(`{"capabilities":["completion","thinking"],"thinking":{"values":[true,"medium"],"default":true},"model_info":{"qwen3.context_length":262144}}`))
	if err != nil || facts.Thinking == nil || len(facts.Thinking.Values) != 2 || facts.Thinking.Default == nil ||
		facts.Thinking.Values[0] != (seam.ModelThinkingValue{Type: "boolean", Value: "true"}) ||
		facts.Thinking.Values[1] != (seam.ModelThinkingValue{Type: "string", Value: "medium"}) ||
		*facts.Thinking.Default != (seam.ModelThinkingValue{Type: "boolean", Value: "true"}) {
		t.Fatalf("thinking metadata = %+v, err=%v", facts.Thinking, err)
	}
}

func TestDecodeRefusesPartialOrAmbiguousInventory(t *testing.T) {
	for name, tc := range map[string]struct {
		raw  string
		want error
	}{
		"missing":   {`{}`, ErrMissing},
		"null":      {`{"models":null}`, ErrMissing},
		"trailing":  {`{"models":[]} {}`, ErrInvalid},
		"duplicate": {`{"models":[{"name":"same"},{"model":"same"}]}`, ErrInvalid},
		"bad-id":    {`{"models":[{"name":"bad model"}]}`, ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(tc.raw)); !errors.Is(err, tc.want) {
				t.Fatalf("decode error = %v, want %v", err, tc.want)
			}
		})
	}
	tooMany := `{"models":[` + strings.TrimSuffix(strings.Repeat(`{"name":"x"},`, seam.ProviderModelLimit+1), ",") + `]}`
	if _, err := Decode([]byte(tooMany)); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversized inventory error = %v, want %v", err, ErrLimit)
	}
}
