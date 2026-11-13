package systemone

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/routing"
)

type tagList struct {
	Models []struct {
		Name   string `json:"name"`
		Model  string `json:"model"`
		Digest string `json:"digest"`
	} `json:"models"`
}

// tagsOnce is one status read's /api/tags answer. Ollama builds that list from
// every model it holds, which took 1.0-1.7 s on the 2026-11-13 witness, and
// one status read used to ask for it three times (both builds while the
// processor is unknown, then the selected one).
type tagsOnce struct {
	read bool
	tags tagList
	err  error
}

// list reads /api/tags the first time and answers later calls from that read.
func (t *tagsOnce) list(ctx context.Context, c *Client) (tagList, error) {
	if !t.read {
		t.read = true
		t.err = c.getJSON(ctx, "/api/tags", 4<<20, &t.tags)
	}
	return t.tags, t.err
}

// digest is the manifest digest Ollama holds for spec's tag, "sha256:<hex>",
// or "" when the tag is absent.
func (t *tagsOnce) digest(ctx context.Context, c *Client, spec routing.DecisionSpec) (string, error) {
	tags, err := t.list(ctx, c)
	if err != nil {
		return "", err
	}
	for _, model := range tags.Models {
		if model.Name == spec.Model || model.Model == spec.Model {
			return "sha256:" + strings.TrimPrefix(model.Digest, "sha256:"), nil
		}
	}
	return "", nil
}

// tagDigest reads /api/tags for spec alone (after a download, say).
func (c *Client) tagDigest(ctx context.Context, spec routing.DecisionSpec) (string, error) {
	return (&tagsOnce{}).digest(ctx, c, spec)
}
