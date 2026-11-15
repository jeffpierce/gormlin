package providergeneration

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

func TestReleasedReservationDoesNotConsumeCapacityOrReuseGeneration(t *testing.T) {
	store := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	routes := []RouteIdentity{{RouteInstanceID: "route", AccountID: "account", RouteTypeID: "type"}}
	first, err := store.Reserve(context.Background(), "first", 1, routes)
	if err != nil {
		t.Fatal(err)
	}
	store.Release("first", "failed")
	store.Release("first", "failed")
	if len(store.reservations) != 0 {
		t.Fatal("terminal reservation retained")
	}
	second, err := store.Reserve(context.Background(), "second", 1, routes)
	if err != nil {
		t.Fatal(err)
	}
	if second.Routes[0].Generation <= first.Routes[0].Generation {
		t.Fatal("generation reused after release")
	}
	if _, exists, err := store.Read(context.Background(), "second"); err != nil || !exists {
		t.Fatal("active reservation lost")
	}
}
