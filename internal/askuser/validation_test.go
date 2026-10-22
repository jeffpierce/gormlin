package askuser

import (
	"strings"
	"testing"
)

func validRequestFixture() Request {
	return Request{Question: "Choose one", Options: []Option{{Label: "A"}, {Label: "B"}}}
}

func TestValidateRequestFieldNamesAndCharacterLimits(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Request)
		want string
	}{
		{"description overflow", func(r *Request) { r.Options[1].Description = strings.Repeat("x", MaxOptionDescriptionChars+1) }, "options[1].description is 241 characters; maximum is 240"},
		{"question overflow", func(r *Request) { r.Question = strings.Repeat("x", MaxQuestionCharacters+1) }, "question is 4097 characters; maximum is 4096"},
		{"suggested answer overflow", func(r *Request) { r.SuggestedAnswer = strings.Repeat("x", MaxSuggestedAnswerChars+1) }, "suggested_answer is 1025 characters; maximum is 1024"},
		{"blank label", func(r *Request) { r.Options[0].Label = "  " }, "options[0].label must not be blank"},
		{"duplicate label", func(r *Request) { r.Options[1].Label = "a" }, "options[1].label duplicates options[0].label"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := validRequestFixture()
			test.edit(&request)
			if err := validateRequest(request); err == nil || err.Error() != "ERR-ASK-USER-INVALID: "+test.want {
				t.Fatalf("validateRequest error = %v, want field-specific error ending %q", err, test.want)
			}
		})
	}
}

func TestValidateRequestUsesSchemaCharacterCounts(t *testing.T) {
	request := validRequestFixture()
	request.Question = strings.Repeat("é", MaxQuestionCharacters)
	request.Options[0].Label = strings.Repeat("界", MaxOptionLabelCharacters)
	request.Options[1].Description = strings.Repeat("🦝", MaxOptionDescriptionChars)
	request.SuggestedAnswer = strings.Repeat("é", MaxSuggestedAnswerChars)
	if err := validateRequest(request); err != nil {
		t.Fatalf("valid UTF-8 fields at their advertised character limits rejected: %v", err)
	}
	request.Options[1].Description += "x"
	if err := validateRequest(request); err == nil || !strings.Contains(err.Error(), "options[1].description is 241 characters; maximum is 240") {
		t.Fatalf("one character over the description limit = %v", err)
	}
}

func TestValidateRequestRejectsInvalidUTF8WithoutEchoingValue(t *testing.T) {
	request := validRequestFixture()
	request.Options[1].Description = string([]byte{0xff})
	err := validateRequest(request)
	if err == nil || !strings.Contains(err.Error(), "options[1].description must be valid UTF-8") || strings.Contains(err.Error(), "\xff") {
		t.Fatalf("invalid UTF-8 error = %q", err)
	}
}
