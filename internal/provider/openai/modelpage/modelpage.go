// Package modelpage reads the facts OpenAI publishes on a model's own
// documentation page (https://developers.openai.com/api/docs/models/<id>.md).
// OpenAI's /v1/models reports no capabilities, and the page is OpenAI's
// statement of them; Gormlin reads it instead of keeping a copied table
// (Jeff, 2026-11-10: Gormlin said it did not know whether gpt-6.1-sol accepts
// images, while the page says "Input modalities: text, image").
package modelpage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	pageBase = "https://developers.openai.com/api/docs/models/"
	// Bounds of one Read: distinct pages, bytes of one page, concurrent fetches,
	// and the time for all of them together.
	maxPages     = 256
	maxPageBytes = 256 << 10
	workers      = 8
	readDeadline = 20 * time.Second
)

// Facts is what a model page states. It holds only what Gormlin reads today.
type Facts struct {
	InputModalities []string
}

var (
	snapshotDate = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
	pageIDShape  = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,95}$`)
	modalityWord = regexp.MustCompile(`^[a-z]{1,16}$`)
)

// PageID names the page that covers a listed model: a fine-tune is covered by
// its base model's page, and a dated snapshot by the page of the undated name.
// It returns "" for an ID that cannot be a page name.
func PageID(modelID string) string {
	id := modelID
	if rest, ok := strings.CutPrefix(id, "ft:"); ok {
		id, _, _ = strings.Cut(rest, ":")
	}
	id = snapshotDate.ReplaceAllString(id, "")
	if !pageIDShape.MatchString(id) {
		return ""
	}
	return id
}

// Parse reads the "Model details" list of a model page.
func Parse(page []byte) (Facts, error) {
	for _, line := range strings.Split(string(page), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "- Input modalities:")
		if !ok {
			continue
		}
		var modalities []string
		for _, word := range strings.Split(rest, ",") {
			word = strings.ToLower(strings.TrimSpace(word))
			if !modalityWord.MatchString(word) {
				return Facts{}, fmt.Errorf("input modality %q is not a single word", word)
			}
			modalities = append(modalities, word)
		}
		return Facts{InputModalities: modalities}, nil
	}
	return Facts{}, errors.New("the page states no input modalities")
}

// Read fetches the page of every listed model, each distinct page once. It
// returns the facts by model ID, and for each model whose page was not read,
// the cause. A nil client uses a plain client: the pages are public and no
// credential is sent.
func Read(ctx context.Context, client *http.Client, modelIDs []string) (map[string]Facts, map[string]string) {
	if client == nil {
		client = &http.Client{}
	}
	ctx, cancel := context.WithTimeout(ctx, readDeadline)
	defer cancel()
	facts, causes := make(map[string]Facts), make(map[string]string)
	byPage := make(map[string][]string)
	var pages []string
	for _, id := range modelIDs {
		page := PageID(id)
		switch {
		case page == "":
			causes[id] = "model ID is not a page name"
		case byPage[page] == nil && len(pages) == maxPages:
			causes[id] = fmt.Sprintf("more than %d model pages", maxPages)
		default:
			if byPage[page] == nil {
				pages = append(pages, page)
			}
			byPage[page] = append(byPage[page], id)
		}
	}
	type result struct {
		page  string
		facts Facts
		err   error
	}
	queue, results := make(chan string), make(chan result)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			for page := range queue {
				found, err := fetch(ctx, client, page)
				results <- result{page: page, facts: found, err: err}
			}
		}()
	}
	go func() {
		for _, page := range pages {
			queue <- page
		}
		close(queue)
		group.Wait()
		close(results)
	}()
	for r := range results {
		for _, id := range byPage[r.page] {
			if r.err != nil {
				causes[id] = r.err.Error()
			} else {
				facts[id] = r.facts
			}
		}
	}
	return facts, causes
}

func fetch(ctx context.Context, client *http.Client, page string) (Facts, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageBase+page+".md", nil)
	if err != nil {
		return Facts{}, errors.New("request not created")
	}
	req.Header.Set("Accept", "text/markdown, text/plain")
	req.Header.Set("User-Agent", "Gormlin-ModelPage/1.0")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Facts{}, errors.New("page not fetched before the deadline")
		}
		return Facts{}, errors.New("page fetch failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Facts{}, fmt.Errorf("page answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return Facts{}, errors.New("page read failed")
	}
	if len(body) > maxPageBytes {
		return Facts{}, fmt.Errorf("page is over %d bytes", maxPageBytes)
	}
	return Parse(body)
}
