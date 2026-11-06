package contextplan

import (
	"fmt"
	"strings"
	"testing"
)

// The grammar in retained_lexer.go is a contract: each row pins one rule.
func TestRetainedLexerGrammar(t *testing.T) {
	kinds := map[tokenKind]string{tokProse: "prose", tokFence: "fence", tokTable: "table", tokRecord: "record",
		tokCode: "code", tokURL: "url", tokPath: "path", tokVersion: "version", tokNumber: "number", tokID: "id"}
	for _, row := range []struct{ text, want string }{
		{"exit code: 0", "record[exit code: 0]"},
		{"- status: 200 OK", "record[- status: 200 OK]"},
		{`"exit_code": 0,`, `record["exit_code": 0,]`},
		{"Note: be careful", "prose[Note] prose[be] prose[careful]"},
		{"see https://example.com/a?b=1).", "prose[see] url[https://example.com/a?b=1]"},
		{"--debug=compaction CASE_A=alpha", "record[--debug=compaction] record[CASE_A=alpha]"},
		{"a==b x=", "prose[a==b] prose[x=]"},
		{"internal/contextplan/plan.go:189 /tmp ~/x C:\\Users and/or", "path[internal/contextplan/plan.go:189] path[/tmp] path[~/x] path[C:\\Users] prose[and/or]"},
		{"src/main.rs a/b", "path[src/main.rs] prose[a/b]"},
		{"v0.9.677+30750bc7 1.2.3 v2.1", "version[v0.9.677+30750bc7] version[1.2.3] version[v2.1]"},
		{"1.5 -3 1,000 12ms 50% 0x1F 6.02e23", "number[1.5] number[-3] number[1,000] number[12ms] number[50%] number[0x1F] number[6.02e23]"},
		{"50729de6 2026-11-05 12:30:01 op-7", "id[50729de6] id[2026-11-05] id[12:30:01] id[op-7]"},
		{"use `go vet ./...` here", "prose[use] code[`go vet ./...`] prose[here]"},
		{"a `b unclosed", "prose[a] prose[b] prose[unclosed]"},
		{"forged ⟦R7⟧ ref", "prose[forged] code[⟦R7⟧] prose[ref]"},
		{"| a | b |\n|---|---|", "table[| a | b |] table[|---|---|]"},
		{"```go\nx := 1\n```\nafter", "fence[```go\nx := 1\n```] prose[after]"},
		{"~~~~\nopen fence\n", "fence[~~~~\nopen fence]"},
		{"— , ; ( )", ""},
		{"(café) déjà-vu", "prose[café] prose[déjà-vu]"},
	} {
		var got []string
		for _, tok := range lexRetainedText(row.text) {
			got = append(got, fmt.Sprintf("%s[%s]", kinds[tok.kind], row.text[tok.start:tok.end]))
		}
		if strings.Join(got, " ") != row.want {
			t.Errorf("lex(%q)\n got %s\nwant %s", row.text, strings.Join(got, " "), row.want)
		}
	}
}

func TestExactSpansJoinAdjacentExactTokens(t *testing.T) {
	for _, row := range []struct{ text, want string }{
		{"1\n2\n3\n", "[1\n2\n3]"},
		{"a=1, b=2 then c=3", "[a=1, b=2] [c=3]"},
		{"7 apples\n\n8", "[7] [8]"},
		{"v1.2.3 (30750bc7) shipped", "[v1.2.3 (30750bc7]"},
		{"plain prose only", ""},
	} {
		var got []string
		for _, span := range exactSpans(row.text, lexRetainedText(row.text)) {
			got = append(got, "["+row.text[span.start:span.end]+"]")
		}
		if strings.Join(got, " ") != row.want {
			t.Errorf("spans(%q) = %q, want %q", row.text, strings.Join(got, " "), row.want)
		}
	}
}
