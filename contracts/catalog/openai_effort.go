package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

//go:embed openai-effort-capabilities.v1.json
var openAIEffortJSON []byte

// OpenAIEffort is one published model's reasoning-effort facts.
type OpenAIEffort struct {
	Levels  []string `json:"levels"`
	Default string   `json:"default"`
	IDs     []string `json:"ids"`
}

type openAIEffortDoc struct {
	Fetched       string `json:"fetched"`
	PageURLPrefix string `json:"page_url_prefix"`
	Published     struct {
		Models map[string]OpenAIEffort `json:"models"`
	} `json:"published"`
	Unpublished    openAIEffortGroup `json:"unpublished"`
	NotReasoning   openAIEffortGroup `json:"not_reasoning"`
	NotAccepted    openAIEffortGroup `json:"effort_not_accepted"`
	ReasoningNames struct {
		Patterns         []string `json:"patterns"`
		ExcludedSegments []string `json:"excluded_segments"`
	} `json:"reasoning_names"`
}

// openAIEffortGroup maps a page's model ID to the snapshots/aliases it lists.
type openAIEffortGroup struct {
	Models map[string][]string `json:"models"`
}

// openAIEffortEntry is what one listed ID resolves to: its catalog entry and
// the basis kind of that entry's facts.
type openAIEffortEntry struct {
	model string
	kind  string
}

type openAIEffortCatalog struct {
	fetched, pagePrefix string
	published           map[string]OpenAIEffort
	byID                map[string]openAIEffortEntry
	patterns            []*regexp.Regexp
	excluded            map[string]bool
	// accepted[pro] is the set of levels every published model of that kind
	// accepts; unpublished and name-matched reasoning models get it.
	accepted map[bool][]string
}

var (
	openAIEffortOnce sync.Once
	openAIEffortData *openAIEffortCatalog
	openAIEffortErr  error
)

func loadOpenAIEffort() (*openAIEffortCatalog, error) {
	openAIEffortOnce.Do(func() {
		var doc openAIEffortDoc
		if err := json.Unmarshal(openAIEffortJSON, &doc); err != nil {
			openAIEffortErr = fmt.Errorf("catalog: openai effort: %w", err)
			return
		}
		openAIEffortData, openAIEffortErr = buildOpenAIEffort(doc)
	})
	return openAIEffortData, openAIEffortErr
}

func buildOpenAIEffort(doc openAIEffortDoc) (*openAIEffortCatalog, error) {
	c := &openAIEffortCatalog{fetched: doc.Fetched, pagePrefix: doc.PageURLPrefix, published: doc.Published.Models,
		byID: map[string]openAIEffortEntry{}, excluded: map[string]bool{}, accepted: map[bool][]string{}}
	add := func(model, kind string, ids []string) error {
		for _, id := range append([]string{model}, ids...) {
			if prior, seen := c.byID[id]; seen {
				return fmt.Errorf("catalog: openai effort: %q listed under %s/%s and %s/%s", id, prior.kind, prior.model, kind, model)
			}
			c.byID[id] = openAIEffortEntry{model: model, kind: kind}
		}
		return nil
	}
	for model, entry := range doc.Published.Models {
		if len(entry.Levels) == 0 {
			return nil, fmt.Errorf("catalog: openai effort: %q has no levels", model)
		}
		if err := add(model, seam.EffortBasisPublished, entry.IDs); err != nil {
			return nil, err
		}
	}
	for kind, group := range map[string]map[string][]string{seam.EffortBasisUnpublished: doc.Unpublished.Models,
		seam.EffortBasisNotReasoning: doc.NotReasoning.Models, seam.EffortBasisNotAccepted: doc.NotAccepted.Models} {
		for model, ids := range group {
			if err := add(model, kind, ids); err != nil {
				return nil, err
			}
		}
	}
	for _, pattern := range doc.ReasoningNames.Patterns {
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("catalog: openai effort: pattern %q: %w", pattern, err)
		}
		c.patterns = append(c.patterns, compiled)
	}
	for _, segment := range doc.ReasoningNames.ExcludedSegments {
		c.excluded[segment] = true
	}
	for _, pro := range []bool{false, true} {
		c.accepted[pro] = acceptedEverywhere(doc.Published.Models, pro)
		if len(c.accepted[pro]) == 0 {
			return nil, fmt.Errorf("catalog: openai effort: no level is common to every published model (pro=%v)", pro)
		}
	}
	return c, nil
}

// acceptedEverywhere intersects the published levels of every model whose
// name does (pro) or does not have a "pro" segment.
func acceptedEverywhere(models map[string]OpenAIEffort, pro bool) []string {
	var common map[string]bool
	for model, entry := range models {
		if hasSegment(model, "pro") != pro {
			continue
		}
		next := map[string]bool{}
		for _, level := range entry.Levels {
			if common == nil || common[level] {
				next[level] = true
			}
		}
		common = next
	}
	out := make([]string, 0, len(common))
	for level := range common {
		out = append(out, level)
	}
	sort.Strings(out)
	return out
}

func hasSegment(id, segment string) bool {
	for _, part := range strings.Split(id, "-") {
		if part == segment {
			return true
		}
	}
	return false
}
