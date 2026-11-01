package standingagent

import "testing"

func TestParseRoleTools(t *testing.T) {
	list, prose, err := ParseRoleTools("tools[2]: fs,palace_memory.query\nThe job.")
	if err != nil || len(list) != 2 || list[1] != "palace_memory.query" || prose != "The job." {
		t.Fatalf("list=%v prose=%q err=%v", list, prose, err)
	}
	if list, prose, err = ParseRoleTools("Just prose."); err != nil || list != nil || prose != "Just prose." {
		t.Fatalf("no-list role: %v %q %v", list, prose, err)
	}
	if list, _, err = ParseRoleTools("tools[0]:\nNo tools."); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty list must stay non-nil: %v %v", list, err)
	}
	for _, bad := range []string{"tools[2]: fs\nx", "tools[1]: Fs Bad\nx", "tools[x]: fs\nx", "tools[1] fs\nx"} {
		if _, _, err = ParseRoleTools(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	if RoleToolsChanged("tools[1]: fs\nA", "tools[1]: fs\nB") {
		t.Error("prose edit counted as a list change")
	}
	if !RoleToolsChanged("A", "tools[1]: fs\nA") || !RoleToolsChanged("tools[1]: fs\nA", "A") {
		t.Error("adding or dropping a list was not a change")
	}
}
