package bridge

// router_routes_test.go — Gormlin-native; nothing ported. The regression guard for
// the router.go -> router_routes.go split: a mechanical move of ~50 dispatch cases
// is exactly the change that loses one silently, and a lost case does not fail to
// compile — it turns a working surface into an unknown-schema refusal at runtime.
//
// Kind matters. Only command and query envelopes are inbound requests that need a
// route; the reply table is outbound pairing and the event table holds
// host->page-only schemas (accepted, stream, result, error, host.ready) beside the
// one inbound event (stage.rect), so asserting over events would assert a route for
// messages that are never received.

import (
	"testing"
)

// The startup pair is served by StartupSession (startup_session.go), the held-boot
// surface that answers before the Router's ordinary ingress is published. It is
// registered in the same allowlist and deliberately has no Router route, so it is
// named here rather than making the guard vague.
var routedElsewhere = map[string]string{}

func TestEveryInboundSchemaHasARoute(t *testing.T) {
	r := &Router{}
	for _, kind := range []Kind{KindCommand, KindQuery} {
		for schema := range schemaTable[kind] {
			if isConversationSchema(schema) {
				continue // handle() claims these before consulting the table
			}
			if owner, ok := routedElsewhere[schema]; ok {
				if r.routeFor(schema) != nil {
					t.Errorf("schema %q is claimed both by %s and by the Router table", schema, owner)
				}
				continue
			}
			if r.routeFor(schema) == nil {
				t.Errorf("kind %q schema %q is in the allowlist but no route claims it: "+
					"handle() would answer it with an unknown-schema refusal", kind, schema)
			}
		}
	}
}

// The table answers on the schema alone and must not claim a schema it has no
// route for; an unregistered spelling is the caller's error, not a nil-panic.
func TestRouteForRefusesAnUnknownSchema(t *testing.T) {
	r := &Router{}
	for _, schema := range []string{"", "gormlin.not.a.schema.v1", SchemaPalaceIndexStatus + ".v2"} {
		if route := r.routeFor(schema); route != nil {
			t.Errorf("routeFor(%q) returned a route; want nil", schema)
		}
	}
}
