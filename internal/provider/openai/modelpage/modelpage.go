// Package modelpage reads the facts OpenAI publishes on a model's own
// documentation page (https://developers.openai.com/api/docs/models/<id>.md).
// OpenAI's /v1/models reports no capabilities, and the page is OpenAI's
// statement of them; Gormlin reads it instead of trusting a copied table
// (project lead, 2026-11-10: Gormlin said it did not know whether gpt-6.1-sol accepts
// images, while the page says "Input modalities: text, image").
package modelpage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pageBase = "https://developers.openai.com/api/docs/models/"
	// Bounds of one Read: distinct pages, bytes of one page, concurrent fetches,
	// and the time for all of them together. Model discovery allows 30 s for the
	// listing and these pages; 12 s leaves the listing its share.
	maxPages     = 256
	maxPageBytes = 256 << 10
	workers      = 8
	readDeadline = 12 * time.Second
)

// Facts is what a model page states. A zero field is a fact the page does not
// state in the form read here. It holds only what Gormlin reads today.
type Facts struct {
	InputModalities []string
	// EffortLevels are the fixed levels in the page's order.
	// EffortDefault is the one marked "(default)".
	EffortLevels  []string
	EffortDefault string
	// "N context window", "Maximum input tokens: N", "N max output tokens".
	ContextWindow   int64
	MaxInputTokens  int64
	MaxOutputTokens int64
	// LongContextTier is the input size past which the page says the whole
	// request is priced at the long-context rate ("more than 272K input tokens
	// are priced at 2x ..."), in tokens: K is 1,000, as on the pricing page.
	LongContextTier int64
}

// URL is the address of a model page, as shown to the operator.
func URL(page string) string { return pageBase + page }

// InputLimit is the largest input the page allows and whether it is derived:
// the stated maximum input tokens, or, on a page that states only a context
// window and a maximum output, the window less that output (the relation the
// stated pages show: 1,050,000 - 128,000 = 922,000).
func (f Facts) InputLimit() (tokens int64, derived bool) {
	if f.MaxInputTokens > 0 {
		return f.MaxInputTokens, false
	}
	if f.ContextWindow > 0 && f.MaxOutputTokens > 0 && f.ContextWindow > f.MaxOutputTokens {
		return f.ContextWindow - f.MaxOutputTokens, true
	}
	return 0, false
}

var (
	snapshotDate = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
	pageIDShape  = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,95}$`)
	modalityWord = regexp.MustCompile(`^[a-z]{1,16}$`)
	// The ways the pages state effort levels:
	//   "`reasoning.effort` supports `low`, `medium` (default), and `max`."
	//   "Reasoning.effort supports: none, low, medium (default), high and xhigh."
	//   "GPT-5.2 Pro supports reasoning.effort: medium, high, xhigh."
	//   "defaults to (and only supports) `reasoning.effort: high`."
	//   "supports `low`, `medium`, `high`, and `xhigh` reasoning effort settings."
	effortSentences = []*regexp.Regexp{
		regexp.MustCompile("(?is)reasoning\\.effort`?\\s+supports:?\\s+([^.]*)\\."),
		regexp.MustCompile("(?is)supports\\)?\\s+`?reasoning\\.effort:\\s*([^.]*)\\."),
		regexp.MustCompile("(?is)supports\\s+([^.]*?)\\s+reasoning effort settings\\."),
		regexp.MustCompile(`(?i)for a fixed \[reasoning effort\]\([^)]+\),\s+choose\s+([^.]*)\.`),
	}
	finalOr       = regexp.MustCompile(`,? or ([^,]+)$`)
	effortLevel   = regexp.MustCompile(`^([a-z]{1,16})( \(default\))?$`)
	contextWindow = regexp.MustCompile(`^- ([0-9][0-9,]*) context window$`)
	maxInput      = regexp.MustCompile(`^- Maximum input tokens: ([0-9][0-9,]*)$`)
	maxOutput     = regexp.MustCompile(`^- ([0-9][0-9,]*) max output tokens$`)
	longContext   = regexp.MustCompile(`(?i)(?:more than |>)\s*([0-9]{1,5})K input tokens are priced`)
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

// Parse reads a model page: its "Model details" list, its reasoning-effort
// sentence and its long-context price note. It fails when the page states
// none of the model details read here.
func Parse(page []byte) (Facts, error) {
	var facts Facts
	text := string(page)
	counts := []struct {
		pattern *regexp.Regexp
		field   *int64
	}{{contextWindow, &facts.ContextWindow}, {maxInput, &facts.MaxInputTokens}, {maxOutput, &facts.MaxOutputTokens}}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "- Input modalities:"); ok {
			for _, word := range strings.Split(rest, ",") {
				word = strings.ToLower(strings.TrimSpace(word))
				if !modalityWord.MatchString(word) {
					return Facts{}, fmt.Errorf("input modality %q is not a single word", word)
				}
				facts.InputModalities = append(facts.InputModalities, word)
			}
			continue
		}
		for _, count := range counts {
			found := count.pattern.FindStringSubmatch(line)
			if found == nil {
				continue
			}
			tokens, err := strconv.ParseInt(strings.ReplaceAll(found[1], ",", ""), 10, 64)
			if err != nil || tokens <= 0 {
				return Facts{}, fmt.Errorf("token count %q is not a positive number", found[1])
			}
			*count.field = tokens
		}
	}
	facts.EffortLevels, facts.EffortDefault = parseEffort(text)
	if found := longContext.FindStringSubmatch(text); found != nil {
		thousands, _ := strconv.ParseInt(found[1], 10, 64)
		facts.LongContextTier = thousands * 1000
	}
	if len(facts.InputModalities) == 0 && len(facts.EffortLevels) == 0 && facts.ContextWindow == 0 && facts.MaxOutputTokens == 0 {
		return Facts{}, errors.New("the page states no model details")
	}
	return facts, nil
}

// parseEffort reads the levels of the effort sentence. A sentence with a word
// that is not a plain level is not read at all: half a list would be wrong.
func parseEffort(text string) ([]string, string) {
	var found []string
	for _, sentence := range effortSentences {
		if found = sentence.FindStringSubmatch(text); found != nil {
			break
		}
	}
	if found == nil {
		return nil, ""
	}
	// One line first (the sentence wraps before its last level on some pages),
	// then normalize "and" and the final "or" to commas.
	list := strings.Join(strings.Fields(strings.ReplaceAll(found[1], "`", "")), " ")
	list = finalOr.ReplaceAllString(list, ", $1")
	list = strings.ReplaceAll(" "+list, " and ", ", ")
	var levels []string
	stated := ""
	for _, item := range strings.Split(list, ",") {
		item = strings.Join(strings.Fields(strings.ToLower(item)), " ")
		if item == "" {
			continue
		}
		level := effortLevel.FindStringSubmatch(item)
		if level == nil {
			return nil, ""
		}
		levels = append(levels, level[1])
		if level[2] != "" {
			stated = level[1]
		}
	}
	return levels, stated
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
