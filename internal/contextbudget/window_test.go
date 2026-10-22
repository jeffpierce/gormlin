package contextbudget

import "testing"

func TestConfiguredWindowOnlyReducesProviderLimit(t *testing.T) {
	for _, example := range []struct{ provider, configured, want int64 }{
		{1_000_000, 200_000, 200_000}, {200_000, 1_000_000, 200_000}, {0, 200_000, 200_000},
		{1_000_000, 0, 1_000_000}, {1_000_000, -1, 1_000_000},
	} {
		if got := LimitWindow(example.provider, &example.configured); got != example.want {
			t.Fatalf("provider %d, configured %d: got %d, want %d", example.provider, example.configured, got, example.want)
		}
	}
	if got := LimitWindow(1_000_000, nil); got != 1_000_000 {
		t.Fatal("absent override changed the provider budget")
	}
}
