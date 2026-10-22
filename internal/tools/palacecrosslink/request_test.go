package palacecrosslink

// request_test.go — targeted regression cover for the one rule this decoder
// exists to hold: "Strict decoding rejects unknown and trailing fields, and
// mutation requests omit query fields." A field accepted on the wrong action
// would either do nothing (an unobserved state) or change the mutation's request
// digest without changing its effect, which would let two different payloads
// replay as one command.
//
// W-native; no quarry provenance. The quarry exposed no cross-database tool.

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func decodeCause(t *testing.T, raw string) error {
	t.Helper()
	_, err := decode(json.RawMessage(raw))
	if err == nil {
		t.Fatalf("expected a refusal for %s", raw)
	}
	typed, ok := err.(*Error)
	if !ok {
		t.Fatalf("expected a family error, got %T", err)
	}
	if typed.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("code = %s, want %s", typed.Code, seam.CodeProtocolUnqualified)
	}
	return err
}

func TestDecodeRejectsUnknownAndTrailingFields(t *testing.T) {
	decodeCause(t, `{"action":"query","database":"prime","memory_id":1,"surprise":true}`)
	decodeCause(t, `{"action":"query","database":"prime","memory_id":1}{"action":"query"}`)
	decodeCause(t, `{"action":"sideways"}`)
	decodeCause(t, ``)
}

func TestDecodeKeepsQueryAndMutationFieldsApart(t *testing.T) {
	// A read carrying a mutation field.
	decodeCause(t, `{"action":"query","database":"prime","memory_id":1,"command_id":"c1"}`)
	decodeCause(t, `{"action":"follow","database":"prime","memory_id":1,"databases":["prime"],"class":1}`)
	// A mutation carrying a query field.
	decodeCause(t, `{"action":"link","command_id":"c1","database":"prime","source_db":"prime","source_id":1,`+
		`"target_db":"vault","target_id":1,"relation_type":"relates_to","class":1,"strength":1,"expected_revision":0}`)
	// query never takes a scope: it resolves no foreign endpoint.
	decodeCause(t, `{"action":"query","database":"prime","memory_id":1,"databases":["prime"]}`)
	// follow always needs one, and it must include the database being followed.
	decodeCause(t, `{"action":"follow","database":"prime","memory_id":1}`)
	decodeCause(t, `{"action":"follow","database":"prime","memory_id":1,"databases":["vault"]}`)
	// unlink takes no strength and no bidirectional flag: both would travel in the
	// request digest while changing nothing about the removal.
	decodeCause(t, `{"action":"unlink","command_id":"c1","source_db":"prime","source_id":1,"target_db":"vault",`+
		`"target_id":1,"relation_type":"relates_to","class":1,"expected_revision":1,"strength":1}`)
	decodeCause(t, `{"action":"unlink","command_id":"c1","source_db":"prime","source_id":1,"target_db":"vault",`+
		`"target_id":1,"relation_type":"relates_to","class":1,"expected_revision":1,"bidirectional":true}`)
	// A same-database crosslink refuses at the tool, as it does at the command.
	decodeCause(t, `{"action":"link","command_id":"c1","source_db":"prime","source_id":1,"target_db":"prime",`+
		`"target_id":2,"relation_type":"relates_to","class":1,"strength":1,"expected_revision":0}`)
	// expected_revision is required, so an omitted fence is never an unfenced edit.
	decodeCause(t, `{"action":"link","command_id":"c1","source_db":"prime","source_id":1,"target_db":"vault",`+
		`"target_id":1,"relation_type":"relates_to","class":1,"strength":1}`)
}

func TestDecodeBuildsTheSeamRequests(t *testing.T) {
	p, err := decode(json.RawMessage(`{"action":"query","database":"prime","memory_id":7,"offset":2,"limit":10}`))
	if err != nil {
		t.Fatal(err)
	}
	query := p.query()
	if query.Database != "prime" || query.MemoryID != 7 || query.Offset != 2 || query.Limit != 10 {
		t.Fatalf("query = %+v", query)
	}

	p, err = decode(json.RawMessage(`{"action":"follow","database":"prime","memory_id":7,"databases":["prime","vault"]}`))
	if err != nil {
		t.Fatal(err)
	}
	follow := p.follow()
	if len(follow.Databases) != 2 || follow.Databases[0] != "prime" {
		t.Fatalf("follow = %+v", follow)
	}
	if follow.Limit != 0 {
		t.Fatalf("follow limit = %d, want 0 so the service applies its own default", follow.Limit)
	}

	p, err = decode(json.RawMessage(`{"action":"link","command_id":"c1","source_db":"prime","source_id":1,` +
		`"target_db":"vault","target_id":2,"relation_type":"relates_to","class":1,"strength":1.5,` +
		`"bidirectional":true,"expected_revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	mutation := p.mutation()
	if mutation.CommandID != "c1" || mutation.Action != "link" || mutation.Class != 1 || !mutation.Bidirectional {
		t.Fatalf("mutation = %+v", mutation)
	}
	if mutation.Strength == nil || *mutation.Strength != 1.5 {
		t.Fatalf("mutation strength = %v, want 1.5 preserved for ruling 22's clamp", mutation.Strength)
	}
	if mutation.ExpectedRevision == nil || *mutation.ExpectedRevision != 3 {
		t.Fatalf("mutation expected_revision = %v, want a present 3", mutation.ExpectedRevision)
	}

	// A zero fence is a real value and must survive as a present pointer, so
	// omission stays distinguishable from revision 0.
	p, err = decode(json.RawMessage(`{"action":"unlink","command_id":"c2","source_db":"prime","source_id":1,` +
		`"target_db":"vault","target_id":2,"relation_type":"relates_to","class":1,"expected_revision":0}`))
	if err != nil {
		t.Fatal(err)
	}
	unlink := p.mutation()
	if unlink.ExpectedRevision == nil || *unlink.ExpectedRevision != 0 || unlink.Strength != nil {
		t.Fatalf("unlink = %+v, want a present zero fence and no strength", unlink)
	}
}
