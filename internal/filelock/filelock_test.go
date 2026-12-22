package filelock

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquireWaitsForTheHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	rel, err := TryAcquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(context.Background(), path, 30*time.Millisecond); !errors.Is(err, ErrLocked) {
		t.Fatalf("after the wait: %v, want ErrLocked", err)
	}
	time.AfterFunc(50*time.Millisecond, rel)
	rel2, err := Acquire(context.Background(), path, 30*time.Second)
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	rel2()
}

func TestAcquireStopsWithItsContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	rel, err := TryAcquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := Acquire(ctx, path, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}
