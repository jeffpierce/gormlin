package message

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Stop at credential application: both Responses encoders have produced the
// final HTTP body, but no credential or network access is needed.
type delimitedCapture struct {
	class   seam.AuthClass
	request *http.Request
}

var errDelimitedCaptured = errors.New("captured Responses request")

func (*delimitedCapture) ReferenceID() seam.CredentialReferenceID { return "capture" }
func (*delimitedCapture) Generation() int64                       { return 1 }
func (c *delimitedCapture) AuthClass() seam.AuthClass             { return c.class }
func (c *delimitedCapture) Apply(r *http.Request) error {
	c.request = r
	return errDelimitedCaptured
}

func TestDelimitedAttachmentsKeepAllRowsInResponses(t *testing.T) {
	store := objects.Store{Root: t.TempDir()}
	a := attachDocsAuthority(t, store)
	var input seam.Content
	var rows []string
	for _, file := range []struct{ ext, media, sep string }{
		{"csv", "text/csv", ","}, {"tsv", "text/tab-separated-values", "\t"}, {"iif", "text/tab-separated-values", "\t"},
	} {
		var text strings.Builder
		for i := 1; i <= 1100; i++ {
			fmt.Fprintf(&text, "%d%s%s\n", i, file.sep, file.ext)
		}
		rows = append(rows, text.String())
		input.Blocks = append(input.Blocks, attachDocsPut(t, store, "rows."+file.ext, file.media, []byte(text.String())).block)
	}
	for _, route := range []seam.OpaqueID{openai.RouteType, openai.SubscriptionRouteType} {
		t.Run(string(route), func(t *testing.T) {
			binding := seam.BindingCoordinate{ModelBindingID: "model", AccountID: "account", RouteInstanceID: "route", RouteTypeID: route, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
			capture := &delimitedCapture{class: seam.AuthClassAPIKey}
			newAdapter := openai.NewAdapter
			if route == openai.SubscriptionRouteType {
				newAdapter, capture.class = openai.NewSubscriptionAdapter, seam.AuthClassSubscriptionOAuth
			}
			adapter, err := newAdapter(binding, "https://api.openai.com", &http.Client{}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			req := seam.DispatchRequest{Binding: binding, Credential: capture, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ConversationID: "conversation", Input: input}}
			got, _, err := a.hydrateImages(t.Context(), adapter, req, false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = adapter.Dispatch(t.Context(), got, &fakeSink{})
			if !errors.Is(err, errDelimitedCaptured) || capture.request.URL.Path != "/v1/responses" {
				t.Fatalf("expected Responses capture: %v", err)
			}
			defer capture.request.Body.Close()
			body, err := io.ReadAll(io.LimitReader(capture.request.Body, 1<<20))
			if err != nil || !json.Valid(body) || bytes.Contains(body, []byte(`"input_file"`)) {
				t.Fatalf("wanted inline text, not a spreadsheet preview: %v", err)
			}
			for i, text := range rows {
				encoded, err := json.Marshal(text)
				if err != nil || bytes.Count(body, encoded[1:len(encoded)-1]) != 1 {
					t.Fatalf("%s: expected all 1,100 rows exactly once", input.Blocks[i].Filename)
				}
			}
		})
	}
}
