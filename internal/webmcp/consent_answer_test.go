package webmcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

const consentPageURL = "https://shop.test/cart"

var consentPageContext = seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}

// consentPage is the page behind the port: it answers every execute it is sent.
type consentPage struct {
	svc      *Service
	executed atomic.Int32
}

func (p *consentPage) Post(_ context.Context, handle int32, target seam.BrowserReadContext, callID, body string) error {
	var sent struct{ Type string }
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		return err
	}
	if sent.Type == seam.WebMCPMsgExecute {
		p.executed.Add(1)
		p.svc.PageMessage(seam.WebMCPPageMessage{Handle: handle, Context: target, FrameURL: consentPageURL,
			Type: seam.WebMCPMsgResult, Body: `{"call_id":"` + callID + `","ok":true,"value":"added"}`})
	}
	return nil
}

type consentTabs struct{}

func (consentTabs) Active() (ActiveTab, bool) {
	return ActiveTab{Handle: 5, TabID: "tab", URL: consentPageURL, Title: "Shop"}, true
}
func (t consentTabs) Lookup(int32) (ActiveTab, bool) { return t.Active() }

type consentCall struct {
	result CallResult
	err    error
}

// askedConsent runs the real service up to an open question about add_to_cart.
func askedConsent(t *testing.T) (*Service, *consentPage, seam.WebMCPPendingConsent, context.CancelFunc, <-chan consentCall) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	page := &consentPage{}
	s, err := New(context.Background(), Config{Pages: page, Tabs: consentTabs{}, Settings: settingsfile.New(files, nil),
		Palace: struct{ Palace }{}, RedactURL: func(url string) string { return url }})
	if err != nil {
		t.Fatal(err)
	}
	s.index.discardPending() // no Palace here: nothing is queued for it
	page.svc = s
	t.Cleanup(func() {
		s.Stop()
		wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.WaitRetired(wait); err != nil {
			t.Error(err)
		}
	})
	s.PageMessage(seam.WebMCPPageMessage{Handle: 5, Context: consentPageContext, FrameURL: consentPageURL,
		Type: seam.WebMCPMsgHello, Body: `{"secure":true}`})
	s.PageMessage(seam.WebMCPPageMessage{Handle: 5, Context: consentPageContext, FrameURL: consentPageURL, Type: seam.WebMCPMsgTools,
		Body: `{"seq":1,"tools":[{"name":"add_to_cart","description":"Adds it","input_schema":{},"kind":"imperative",` +
			`"annotations":{"read_only":false,"untrusted_content":false,"consequential":false,"debugging":false}}]}`})
	waitUntil(t, "the page's tool", func() bool { return len(consentState(t, s).Active.Tools) == 1 })

	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	prepared, err := s.Prepare(ctx, CallRequest{Tool: "add_to_cart", Caller: Caller{OperationID: "op", ToolCallID: "tc"}})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan consentCall, 1)
	go func() {
		result, err := s.Execute(ctx, prepared)
		ended <- consentCall{result, err}
	}()
	waitUntil(t, "the question", func() bool { return len(consentState(t, s).Consents) == 1 })
	return s, page, consentState(t, s).Consents[0], stop, ended
}

func consentState(t *testing.T, s *Service) seam.WebMCPState {
	t.Helper()
	state, err := s.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never came", what)
		}
	}
}

func endOfCall(t *testing.T, ended <-chan consentCall) consentCall {
	t.Helper()
	select {
	case end := <-ended:
		return end
	case <-time.After(5 * time.Second):
		t.Fatal("the call is still waiting")
		return consentCall{}
	}
}

// Each answer to an open question settles the agent's call: Allow once and
// Always allow run the tool, Deny ends the call as denied, and the last two are
// remembered for the site.
func TestAnswerSettlesTheOpenConsent(t *testing.T) {
	for _, tc := range []struct {
		decision seam.WebMCPConsentDecision
		grant    seam.WebMCPGrant // "" when nothing is saved
		runs     int32
	}{
		{seam.WebMCPConsentAllowOnce, "", 1},
		{seam.WebMCPConsentAllowAlways, seam.WebMCPGrantAllow, 1},
		{seam.WebMCPConsentDeny, seam.WebMCPGrantDeny, 0},
	} {
		t.Run(string(tc.decision), func(t *testing.T) {
			s, page, asked, _, ended := askedConsent(t)
			reply, err := s.AnswerConsent(context.Background(), seam.WebMCPConsentAnswer{ConsentID: asked.ConsentID,
				CommandID: seam.NewOpaqueID(), Decision: tc.decision})
			if err != nil {
				t.Fatalf("the answer was refused: %v", err)
			}
			if reply.Decision != tc.decision || reply.GrantWritten != (tc.grant != "") {
				t.Errorf("reply = %+v", reply)
			}
			end := endOfCall(t, ended)
			if tc.runs == 1 {
				if end.err != nil || end.result.Outcome != seam.WebMCPOutcomeOK || string(end.result.Value) != `"added"` {
					t.Errorf("the allowed call ended with %+v, %v", end.result, end.err)
				}
			} else {
				var denied *seam.WebMCPError
				if !errors.As(end.err, &denied) || denied.Code != seam.CodeWebMCPDenied || denied.Cause != seam.WebMCPCauseOperatorDeny {
					t.Errorf("the denied call ended with %v", end.err)
				}
			}
			if ran := page.executed.Load(); ran != tc.runs {
				t.Errorf("the page ran the tool %d times, want %d", ran, tc.runs)
			}
			var saved grantSet
			if _, err := s.cfg.Settings.Read(grantsSection, &saved); err != nil {
				t.Fatal(err)
			}
			if got := saved["https://shop.test"].Tools["add_to_cart"].Decision; got != tc.grant {
				t.Errorf("saved decision = %q, want %q", got, tc.grant)
			}
		})
	}
}

// A question ends with its call: an answer after the stop changes nothing.
func TestAnswerAfterTheCallStoppedIsRefused(t *testing.T) {
	s, page, asked, stop, ended := askedConsent(t)
	stop()
	if end := endOfCall(t, ended); end.err == nil {
		t.Fatalf("the stopped call succeeded: %+v", end.result)
	}
	_, err := s.AnswerConsent(context.Background(), seam.WebMCPConsentAnswer{ConsentID: asked.ConsentID,
		CommandID: seam.NewOpaqueID(), Decision: seam.WebMCPConsentAllowAlways})
	var refused *seam.WebMCPError
	if !errors.As(err, &refused) || refused.Code != seam.CodeWebMCPAnswerRefused || refused.Cause != seam.WebMCPCauseConsentClosed {
		t.Fatalf("answer after the stop: %v, want consent_closed", err)
	}
	var saved grantSet
	if _, err := s.cfg.Settings.Read(grantsSection, &saved); err != nil || len(saved) != 0 || page.executed.Load() != 0 {
		t.Fatalf("the late answer had an effect: saved=%v runs=%d err=%v", saved, page.executed.Load(), err)
	}
}
