package gemini

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestDiscoverGeminiInputModalitiesDoNotSendPixelsToTTS(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[
		  {"name":"models/gemini-3.8-flash-tts","supportedGenerationMethods":["generateContent"]},
		  {"name":"models/gemini-fixture-text","supportedGenerationMethods":["generateContent"],"inputModalities":["TEXT"]},
		  {"name":"models/gemini-fixture-vision","supportedGenerationMethods":["generateContent"],"supportedInputModalities":["TEXT","IMAGE"]},
		  {"name":"models/gemini-3.7-transcribe","supportedGenerationMethods":["generateContent"]}
		]}`))
	}))
	defer server.Close()
	list, err := DiscoverModelsWithHTTP(context.Background(), server.Client(), server.URL, func(*http.Request) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"models/gemini-3.8-flash-tts":  {"text"},
		"models/gemini-fixture-text":   {"text"},
		"models/gemini-fixture-vision": {"text", "image"},
		"models/gemini-3.7-transcribe": {"audio"},
	}
	if len(list.Models) != len(want) {
		t.Fatalf("models = %+v", list.Models)
	}
	for _, model := range list.Models {
		if model.Capabilities == nil || !reflect.DeepEqual(model.Capabilities.InputModalities, want[model.ID]) {
			t.Errorf("model %s: capabilities %v, want input modalities %v", model.ID, model.Capabilities, want[model.ID])
		}
	}
}
