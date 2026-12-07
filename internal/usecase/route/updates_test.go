package route

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTripGate(t *testing.T) {
	u := New(nil, nil)
	id := uuid.New()
	release, err := u.acquire(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	other, err := u.acquire(t.Context(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	other()
	waiting, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if _, err := u.acquire(waiting, id); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("acquired occupied trip: %v", err)
	}
	release()
	if _, err := u.acquire(waiting, id); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled caller: %v", err)
	}
	release, err = u.acquire(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if len(u.gates) != 0 {
		t.Fatalf("gates retained: %d", len(u.gates))
	}
}
