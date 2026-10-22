package appserver

// Value-level cover for the model/list arm, driven through the real transport:
// each case scripts an app-server on the other end of a real pipe, so the
// framing, the initialize/initialized handshake, request ids, and the reply
// decode are all the production ones. No process is spawned.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// scriptedReply answers one client request. Returning false writes nothing,
// which is how a hung server is scripted.
type scriptedReply func(id int64, method string, params json.RawMessage) (string, bool)

// dialScripted wires a Conn to a scripted server over two pipes and completes
// the real handshake. The returned Conn is closed by the test's cleanup.
func dialScripted(t *testing.T, reply scriptedReply) *Conn {
	t.Helper()
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	go func() {
		defer serverOut.Close()
		sc := bufio.NewScanner(serverIn)
		sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
		for sc.Scan() {
			var env struct {
				ID     *int64          `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(sc.Bytes(), &env); err != nil || env.ID == nil {
				continue
			}
			if env.Method == MethodInitialize {
				fmt.Fprintf(serverOut, `{"id":%d,"result":{"userAgent":"scripted","codexHome":"","platformFamily":"test","platformOs":"test"}}`+"\n", *env.ID)
				continue
			}
			line, ok := reply(*env.ID, env.Method, env.Params)
			if !ok {
				continue
			}
			fmt.Fprintln(serverOut, line)
		}
	}()
	conn := newConn(Options{ClientName: "gormlin-test"}, clientOut, clientIn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.handshake(ctx); err != nil {
		t.Fatalf("scripted handshake: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(); _ = serverIn.Close() })
	return conn
}

// pagedCatalog scripts a server that hands out rows a page at a time.
func pagedCatalog(t *testing.T, pages [][]string, cursors []string, observed *[]ModelListParams) scriptedReply {
	t.Helper()
	page := 0
	return func(id int64, method string, params json.RawMessage) (string, bool) {
		if method != MethodModelList {
			return fmt.Sprintf(`{"id":%d,"error":{"code":-32601,"message":"no"}}`, id), true
		}
		var decoded ModelListParams
		if err := json.Unmarshal(params, &decoded); err != nil {
			t.Errorf("params did not decode as ModelListParams: %v", err)
		}
		if observed != nil {
			*observed = append(*observed, decoded)
		}
		rows := make([]string, 0, len(pages[page]))
		for _, id := range pages[page] {
			rows = append(rows, fmt.Sprintf(`{"id":%q,"model":%q,"displayName":%q,"description":"","hidden":false,"isDefault":false,"defaultReasoningEffort":"medium","supportedReasoningEfforts":[]}`, id, id, strings.ToUpper(id)))
		}
		next := "null"
		if cursors[page] != "" {
			next = fmt.Sprintf("%q", cursors[page])
		}
		page++
		return fmt.Sprintf(`{"id":%d,"result":{"data":[%s],"nextCursor":%s}}`, id, strings.Join(rows, ","), next), true
	}
}

func listWithin(t *testing.T, conn *Conn, options ModelListOptions, within time.Duration) (ModelListResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	return ListModels(ctx, conn, options)
}

func TestListModelsPagesToExhaustion(t *testing.T) {
	var observed []ModelListParams
	conn := dialScripted(t, pagedCatalog(t, [][]string{{"a", "b"}, {"c"}, {"d"}}, []string{"c1", "c2", ""}, &observed))
	result, err := listWithin(t, conn, ModelListOptions{PageSize: 2}, 5*time.Second)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if result.Pages != 3 || len(result.Models) != 4 {
		t.Fatalf("pages=%d models=%d, want 3 and 4", result.Pages, len(result.Models))
	}
	if got := []string{result.Models[0].Model, result.Models[3].Model}; got[0] != "a" || got[1] != "d" {
		t.Fatalf("page order lost: %v", got)
	}
	if len(observed) != 3 {
		t.Fatalf("observed %d requests, want 3", len(observed))
	}
	if observed[0].Cursor != nil {
		t.Fatalf("first request carried a cursor")
	}
	for i, params := range observed {
		if params.IncludeHidden == nil || *params.IncludeHidden {
			t.Fatalf("request %d did not ask for includeHidden=false", i)
		}
		if params.Limit == nil || *params.Limit != 2 {
			t.Fatalf("request %d did not carry the page size", i)
		}
	}
	if observed[1].Cursor == nil || *observed[1].Cursor != "c1" || observed[2].Cursor == nil || *observed[2].Cursor != "c2" {
		t.Fatalf("cursors were not carried forward: %v", observed)
	}
}

func TestListModelsIncludeHiddenIsRequestedWhenAsked(t *testing.T) {
	var observed []ModelListParams
	conn := dialScripted(t, pagedCatalog(t, [][]string{{"a"}}, []string{""}, &observed))
	if _, err := listWithin(t, conn, ModelListOptions{IncludeHidden: true}, 5*time.Second); err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if observed[0].IncludeHidden == nil || !*observed[0].IncludeHidden {
		t.Fatalf("includeHidden was not requested")
	}
}

func TestListModelsHiddenRowsArriveDecoded(t *testing.T) {
	// The server owns visibility, but a hidden row that still arrives must
	// decode with its flag intact so the consumer can drop it.
	conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
		return fmt.Sprintf(`{"id":%d,"result":{"data":[{"id":"a","model":"a","displayName":"A","description":"","hidden":true,"isDefault":false,"defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low","description":"d"}],"inputModalities":["text","image"]}],"nextCursor":null}}`, id), true
	})
	result, err := listWithin(t, conn, ModelListOptions{}, 5*time.Second)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	row := result.Models[0]
	if !row.Hidden || len(row.SupportedReasoningEfforts) != 1 || row.SupportedReasoningEfforts[0].ReasoningEffort != "low" {
		t.Fatalf("hidden row decoded wrong: %+v", row)
	}
	if len(row.InputModalities) != 2 {
		t.Fatalf("input modalities decoded wrong: %+v", row.InputModalities)
	}
}

func causeOf(t *testing.T, err error) ModelListCause {
	t.Helper()
	var listing *ModelListError
	if !errors.As(err, &listing) {
		t.Fatalf("error was not a ModelListError: %v", err)
	}
	return listing.Cause
}

func TestListModelsMethodAbsentIsNamed(t *testing.T) {
	conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
		return fmt.Sprintf(`{"id":%d,"error":{"code":-32601,"message":"Method not found"}}`, id), true
	})
	_, err := listWithin(t, conn, ModelListOptions{}, 5*time.Second)
	if got := causeOf(t, err); got != ModelListMethodAbsent {
		t.Fatalf("cause %q, want %q", got, ModelListMethodAbsent)
	}
}

func TestListModelsSignInRefusalIsNamed(t *testing.T) {
	conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
		return fmt.Sprintf(`{"id":%d,"error":{"code":-32603,"message":"You are not logged in. Run codex login."}}`, id), true
	})
	_, err := listWithin(t, conn, ModelListOptions{}, 5*time.Second)
	if got := causeOf(t, err); got != ModelListNotSignedIn {
		t.Fatalf("cause %q, want %q", got, ModelListNotSignedIn)
	}
	if strings.Contains(err.Error(), "codex login") {
		t.Fatalf("provider text escaped into the error: %v", err)
	}
}

func TestListModelsOtherRefusalIsNamed(t *testing.T) {
	conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
		return fmt.Sprintf(`{"id":%d,"error":{"code":-32603,"message":"catalog service unreachable"}}`, id), true
	})
	_, err := listWithin(t, conn, ModelListOptions{}, 5*time.Second)
	if got := causeOf(t, err); got != ModelListRefused {
		t.Fatalf("cause %q, want %q", got, ModelListRefused)
	}
}

func TestListModelsProtocolDriftIsNamed(t *testing.T) {
	for name, result := range map[string]string{
		"data key absent":   `{"nextCursor":null}`,
		"data not a list":   `{"data":{"gpt":"x"}}`,
		"row names no id":   `{"data":[{"id":"","model":"","displayName":"X","hidden":false,"isDefault":false}],"nextCursor":null}`,
		"result not object": `"catalog"`,
	} {
		t.Run(name, func(t *testing.T) {
			body := result
			conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
				return fmt.Sprintf(`{"id":%d,"result":%s}`, id, body), true
			})
			_, err := listWithin(t, conn, ModelListOptions{}, 5*time.Second)
			if got := causeOf(t, err); got != ModelListProtocolDrift {
				t.Fatalf("cause %q, want %q", got, ModelListProtocolDrift)
			}
		})
	}
}

func TestListModelsDeadlineIsNotAnInventory(t *testing.T) {
	conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
		return "", false // the server never answers
	})
	started := time.Now()
	result, err := listWithin(t, conn, ModelListOptions{}, 300*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error %v, want a deadline", err)
	}
	if len(result.Models) != 0 || result.Pages != 0 {
		t.Fatalf("a timed-out listing returned rows: %+v", result)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("the deadline did not bound the call: %v", elapsed)
	}
}

func TestListModelsRepeatedCursorIsUnbounded(t *testing.T) {
	conn := dialScripted(t, func(id int64, method string, params json.RawMessage) (string, bool) {
		return fmt.Sprintf(`{"id":%d,"result":{"data":[{"id":"a","model":"a","displayName":"A","hidden":false,"isDefault":false}],"nextCursor":"same"}}`, id), true
	})
	_, err := listWithin(t, conn, ModelListOptions{}, 5*time.Second)
	if got := causeOf(t, err); got != ModelListUnbounded {
		t.Fatalf("cause %q, want %q", got, ModelListUnbounded)
	}
}

func TestListModelsOverRowLimitIsUnbounded(t *testing.T) {
	conn := dialScripted(t, pagedCatalog(t, [][]string{{"a", "b", "c"}}, []string{""}, nil))
	_, err := listWithin(t, conn, ModelListOptions{MaxModels: 2}, 5*time.Second)
	if got := causeOf(t, err); got != ModelListUnbounded {
		t.Fatalf("cause %q, want %q", got, ModelListUnbounded)
	}
}
