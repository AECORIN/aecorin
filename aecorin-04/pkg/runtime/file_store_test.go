package runtime

import (
	"context"
	"testing"
	"time"
)

func TestFileStoreRoundTrip(t *testing.T) {
	store, err := NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task := Task{ID: "task-1", AgentName: "echo", Input: "hello", State: StateQueued, CreatedAt: time.Now().UTC()}
	if err := store.Create(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Input != task.Input || got.State != StateQueued {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	got.State = StateSucceeded
	if err := store.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	items, err := store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].State != StateSucceeded {
		t.Fatalf("unexpected list: %+v", items)
	}
}
