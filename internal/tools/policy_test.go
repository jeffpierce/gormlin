package tools

import (
	"context"
	"testing"
)

// During the pre-release capability pass, the compatibility policy adapters
// must not silently restore caller or family restrictions.
func TestCompatibilityPoliciesDoNotGateToolCalls(t *testing.T) {
	policies := map[string]Policy{
		"local": AllowAllLocal{},
		"face":  AllowToolFace{Label: "face-a", Families: map[string]bool{"exec": true}},
	}
	for name, policy := range policies {
		for _, origin := range []Origin{{Kind: "local-gui", ID: "user"}, {Kind: "tool-face", ID: "other-face"}, {Kind: "dag-task", ID: "work"}} {
			decision := policy.Decide(context.Background(), origin, "fs", "read", Resource{Kind: "path", Primary: "example"})
			if !decision.Allow || decision.Code != "" {
				t.Errorf("%s refused origin %+v: %+v", name, origin, decision)
			}
		}
	}
}
