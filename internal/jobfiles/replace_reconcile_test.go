package jobfiles

import (
	"context"
	"os"
	"testing"
)

func TestConfirmActiveReplacementExactAndUnknown(t *testing.T) {
	s, files, original := replacementFixture(t)
	next := original
	next.Body = []byte(`{"result":"exact"}`)
	next = PrepareActiveReplacement(next)
	matched, attempted, notify, err := s.ReplaceActiveIfUnchangedDeferred(context.Background(), original, next)
	if err != nil || !matched || notify == nil {
		t.Fatalf("replace=%v err=%v", matched, err)
	}
	notify()
	confirmed, err := s.ConfirmActiveReplacement(context.Background(), attempted)
	if err != nil || !confirmed {
		t.Fatalf("confirmation=%v err=%v", confirmed, err)
	}
	if confirmed, err = s.ConfirmActiveReplacement(context.Background(), original); err == nil || confirmed {
		t.Fatal("different prior envelope was confirmed")
	}
	if err = s.Archive("child"); err != nil {
		t.Fatal(err)
	}
	if confirmed, err = s.ConfirmActiveReplacement(context.Background(), attempted); err == nil || confirmed {
		t.Fatal("archived envelope was confirmed as active")
	}
	if err = s.Unarchive("child"); err != nil {
		t.Fatal(err)
	}
	name, err := files.Path("jobs/child/child.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(name, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if confirmed, err = s.ConfirmActiveReplacement(context.Background(), attempted); err == nil || confirmed {
		t.Fatal("unreadable envelope was confirmed")
	}
}
