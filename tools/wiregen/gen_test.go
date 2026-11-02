package main

import (
	"go/parser"
	"strings"
	"testing"
)

const prelude = "package wire\nimport (\n\t\"encoding/json\"\n\t\"time\"\n)\nvar _ = json.Marshal\nvar _ time.Time\n"

func render(t *testing.T, ld *loader, body string, roots ...string) (string, error) {
	t.Helper()
	f, err := parser.ParseFile(ld.fset, "wire.go", prelude+body, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := ld.check("example.test/wire", parsedFiles(f))
	if err != nil {
		t.Fatal(err)
	}
	return generate(Surface{Name: "t", Pkg: "example.test/wire", Roots: roots}, pkg)
}

func TestGeneratorMapsRules(t *testing.T) {
	ld := loaderForTest(t)
	out, err := render(t, ld, `
type Kind string
const (
	KindA Kind = "a"
	KindB Kind = "b"
)
type Base struct { ID string `+"`json:\"id\"`"+` }
type Msg struct {
	Base
	Kind    Kind              `+"`json:\"kind\"`"+`
	Note    string            `+"`json:\"note,omitempty\"`"+`
	Secret  string            `+"`json:\"-\"`"+`
	Raw     json.RawMessage   `+"`json:\"raw\"`"+`
	At      time.Time         `+"`json:\"at\"`"+`
	Blob    []byte            `+"`json:\"blob\"`"+`
	Tags    map[string]string `+"`json:\"tags\"`"+`
	Maybe   *int              `+"`json:\"maybe\"`"+`
	Rows    []Base            `+"`json:\"rows\"`"+`
}`, "Msg")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"readonly id: string;", "readonly kind: Kind;", "readonly note?: string;",
		"readonly raw: unknown;", "readonly at: string;", "readonly blob: string;",
		"readonly tags: Readonly<Record<string, string>>;", "readonly maybe: number | null;",
		"readonly rows: readonly Base[];", "export type Kind = 'a' | 'b';",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "Secret") || strings.Contains(out, "secret") {
		t.Errorf("json:\"-\" field leaked:\n%s", out)
	}
}

func TestGeneratorFailsHardNamingTypeAndField(t *testing.T) {
	ld := loaderForTest(t)
	cases := map[string]string{
		"untyped any":     "type Bad struct { Data any `json:\"data\"` }",
		"untyped map any": "type Bad struct { Data map[string]any `json:\"data\"` }",
		"int map key":     "type Bad struct { Data map[int]string `json:\"data\"` }",
		"custom marshal":  "type Odd struct{}\nfunc (Odd) MarshalJSON() ([]byte, error) { return nil, nil }\ntype Bad struct { Data Odd `json:\"data\"` }",
		"channel":         "type Bad struct { Data chan int `json:\"data\"` }",
	}
	for name, body := range cases {
		_, err := render(t, ld, body, "Bad")
		if err == nil {
			t.Errorf("%s: expected failure", name)
			continue
		}
		if !strings.Contains(err.Error(), "Bad.data") {
			t.Errorf("%s: error does not name type and field: %v", name, err)
		}
	}
}
