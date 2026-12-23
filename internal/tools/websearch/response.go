package websearch

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

type braveResponse struct {
	Web braveResults `json:"web"`
}

// braveResults is also the shape DuckDuckGoReader returns.
type braveResults struct {
	Results []struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Description string `json:"description"`
	} `json:"results"`
}

type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

func cleanText(raw string, maxRunes int) string {
	clean := html.UnescapeString(tagPattern.ReplaceAllString(raw, ""))
	clean = strings.Join(strings.Fields(clean), " ")
	if utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	return string([]rune(clean)[:maxRunes]) + "…"
}

func validResultURL(raw string) bool {
	if len(raw) > 2048 {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" && parsed.User == nil
}

func resultsFrom(reply braveResponse, count int) []Result {
	out := make([]Result, 0, count)
	for _, item := range reply.Web.Results {
		if len(out) == count {
			break
		}
		if !validResultURL(item.URL) {
			continue
		}
		out = append(out, Result{
			Title: cleanText(item.Title, 200), URL: item.URL,
			Snippet: cleanText(item.Description, 400),
		})
	}
	return out
}
