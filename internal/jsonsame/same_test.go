package jsonsame

import "testing"

func TestSame(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		want       bool
	}{
		{"order", `{"a":1,"b":2}`, `{"b":2,"a":1}`, true},
		{"whitespace", ` [ true, null, {} ] `, `[true,null,{}]`, true},
		{"escapes", `{"\u0061":"\u0062"}`, `{"a":"b"}`, true},
		{"duplicate", `[{"a":1,"\u0061":2}]`, `[{"a":2}]`, false},
		{"both duplicate", `{"a":1,"a":1}`, `{"a":1,"a":1}`, false},
		{"large", `9007199254740993`, `9007199254740992`, false},
		{"exact large", `9007199254740993`, `9007199254740993`, true},
		{"number spelling", `1.0`, `1`, false},
		{"array order", `[1,2]`, `[2,1]`, false},
		{"trailing", `true false`, `true`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := []byte(tc.a), []byte(tc.b)
			if Same(a, b) != tc.want || Same(b, a) != tc.want {
				t.Errorf("Same(%s, %s) in either order should be %t", a, b, tc.want)
			}
		})
	}
}
