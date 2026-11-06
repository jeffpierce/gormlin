package contextwindow

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func syntheticMember(model string, limit int64, cause string) routing.MemberRoute {
	return routing.MemberRoute{Route: seam.RouteModelIntent{RouteTypeID: "RT-SYNTHETIC", VendorModelID: model},
		Listed: limit > 0, InputTokenLimit: limit, Cause: cause}
}

// The meter's one rule for a pool or Auto: the smallest window among the
// admissible members, ties in pool order; an inadmissible member never wins.
func TestSmallestMemberWindowIsTheTightestAdmissibleMember(t *testing.T) {
	pool := routing.Pool{ID: "auto", Name: "Auto"}
	members := []routing.MemberRoute{
		syntheticMember("synthetic-big", 1_000_000, ""),
		syntheticMember("synthetic-tiny", 8_000, "account_route_unusable: synthetic"),
		syntheticMember("synthetic-small-a", 200_000, ""),
		syntheticMember("synthetic-small-b", 200_000, ""),
	}
	member, window, scope := SmallestMemberWindow(pool, members)
	if member == nil || member.VendorModelID != "synthetic-small-a" || window.Tokens != 200_000 {
		t.Fatalf("member=%v window=%d, want synthetic-small-a at 200000", member, window.Tokens)
	}
	if scope.Rule != seam.ContextWindowRuleSmallestMember || scope.Members != 4 || scope.Admissible != 3 ||
		scope.ModelID != "synthetic-small-a" || scope.WindowTokens != 200_000 || scope.PoolID != "auto" {
		t.Fatalf("scope = %+v", scope)
	}
}

func TestSmallestMemberWindowWithNoAdmissibleMemberSaysWhy(t *testing.T) {
	member, _, scope := SmallestMemberWindow(routing.Pool{ID: "pool-x", Name: "x"},
		[]routing.MemberRoute{syntheticMember("synthetic-a", 0, "account_route_unusable: disabled")})
	if member != nil || scope.ModelID != "" || !strings.Contains(scope.Reason, "synthetic-a: account_route_unusable: disabled") {
		t.Fatalf("member=%v scope=%+v, want no member and the cause", member, scope)
	}
}
