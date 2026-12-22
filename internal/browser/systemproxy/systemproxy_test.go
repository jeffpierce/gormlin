package systemproxy

import "testing"

func TestSettingsText(t *testing.T) {
	for _, tc := range []struct{ name, got, want string }{
		{"mac, none", parseScutil("<dictionary> {\n  ExceptionsList : <array> {\n    0 : *.local\n  }\n  HTTPEnable : 0\n}\n"), ""},
		{"mac, https", parseScutil("<dictionary> {\n  HTTPSEnable : 1\n  HTTPSProxy : proxy.example\n}\n"), "fixed"},
		{"mac, script", parseScutil("  ProxyAutoConfigEnable : 1\n"), "script"},
		{"linux, none", environmentProxy(func(string) string { return "" }), ""},
		{"linux, upper case", environmentProxy(func(n string) string { return map[string]string{"HTTPS_PROXY": "p:1"}[n] }), "fixed"},
		{"linux, script", environmentProxy(func(n string) string { return map[string]string{"auto_proxy": "http://p/pac"}[n] }), "script"},
		{"kde, off", kdeProxy("[Proxy Settings]\nProxyType=0\n"), ""},
		{"kde, network", kdeProxy("[Proxy Settings]\nProxyType=3\n"), "network"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
