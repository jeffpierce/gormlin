package schedule

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func strPtr(s string) *string { return &s }

func TestTriggerFromBuildsBrowserTabKind(t *testing.T) {
	trig, err := triggerFrom(request{TriggerURI: strPtr("https://chat.example/t"), TriggerSelector: strPtr(" #messages ")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if trig.Kind != seam.HeartbeatTriggerBrowserTab || trig.URI != "https://chat.example/t" || trig.Selector != "#messages" || trig.Server != "" {
		t.Fatalf("trigger = %+v", trig)
	}
	if trig.MinGapSeconds != seam.HeartbeatTriggerDefaultMinGapSeconds || trig.WhileBusy != seam.HeartbeatWhileBusyDrop {
		t.Fatalf("defaults = %+v", trig)
	}
	if _, err := triggerFrom(request{TriggerServer: strPtr("srv"), TriggerURI: strPtr("x://r"), TriggerSelector: strPtr("#m")}, nil); err == nil {
		t.Fatal("server + selector together was accepted")
	}
	if _, err := triggerFrom(request{TriggerURI: strPtr("https://chat.example/t")}, nil); err == nil {
		t.Fatal("a trigger with no kind field on create was accepted")
	}
}

func TestTriggerFromKeepsAndSwitchesKind(t *testing.T) {
	savedTab := &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/t", Selector: "#m", MinGapSeconds: 5, WhileBusy: seam.HeartbeatWhileBusyDrop}
	// Changing only the gap keeps the browser_tab kind and selector.
	kept, err := triggerFrom(request{TriggerMinGapSeconds: func() *int64 { v := int64(30); return &v }()}, savedTab)
	if err != nil || kept.Kind != seam.HeartbeatTriggerBrowserTab || kept.Selector != "#m" || kept.MinGapSeconds != 30 {
		t.Fatalf("kept = %+v, %v", kept, err)
	}
	// Naming a server switches it to mcp_resource and clears the selector.
	switched, err := triggerFrom(request{TriggerServer: strPtr("srv")}, savedTab)
	if err != nil || switched.Kind != seam.HeartbeatTriggerMCPResource || switched.Server != "srv" || switched.Selector != "" {
		t.Fatalf("switched = %+v, %v", switched, err)
	}
	savedMCP := &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r", MinGapSeconds: 5, WhileBusy: seam.HeartbeatWhileBusyDrop}
	toTab, err := triggerFrom(request{TriggerSelector: strPtr("#m")}, savedMCP)
	if err != nil || toTab.Kind != seam.HeartbeatTriggerBrowserTab || toTab.Server != "" || toTab.Selector != "#m" {
		t.Fatalf("toTab = %+v, %v", toTab, err)
	}
}
