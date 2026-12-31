package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitForState(t *testing.T, rt *Runtime, id string, want TaskState) Task {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		task, err := rt.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if task.State == want {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	task, _ := rt.Get(context.Background(), id)
	t.Fatalf("task state = %s, want %s", task.State, want)
	return Task{}
}

func TestRuntimeLifecycleAndTaskState(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(Definition{Name: "echo", Handler: func(ctx context.Context, input string) (string, error) { return "done: " + input, nil }}); err != nil {
		t.Fatal(err)
	}
	rt, err := New(registry, NewMemoryStore(), Options{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Submit(context.Background(), "echo", "before start"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Submit before Start error = %v", err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	task, err := rt.Submit(context.Background(), "echo", "hello")
	if err != nil {
		t.Fatal(err)
	}
	completed := waitForState(t, rt, task.ID, StateSucceeded)
	if completed.Output != "done: hello" || completed.Attempts != 1 {
		t.Fatalf("unexpected task: %+v", completed)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := rt.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Submit(context.Background(), "echo", "after stop"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Submit after Stop error = %v", err)
	}
}

func TestRuntimeCancellation(t *testing.T) {
	registry := NewRegistry()
	started := make(chan struct{})
	if err := registry.Register(Definition{Name: "wait", Handler: func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}}); err != nil {
		t.Fatal(err)
	}
	rt, _ := New(registry, NewMemoryStore(), Options{Workers: 1})
	if err := rt.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	task, err := rt.Submit(context.Background(), "wait", "cancel me")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	if err := rt.Cancel(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	waitForState(t, rt, task.ID, StateCanceled)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := rt.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeRecoversQueuedAndInterruptedTasks(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	interrupted := Task{ID: "interrupted", AgentName: "echo", Input: "resume me", State: StateRunning, Attempts: 1, CreatedAt: now, UpdatedAt: now}
	if err := store.Create(context.Background(), interrupted); err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	if err := registry.Register(Definition{Name: "echo", Handler: func(ctx context.Context, input string) (string, error) { return "recovered: " + input, nil }}); err != nil {
		t.Fatal(err)
	}
	rt, err := New(registry, store, Options{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	completed := waitForState(t, rt, "interrupted", StateSucceeded)
	if completed.Output != "recovered: resume me" || completed.Attempts != 2 {
		t.Fatalf("task was not recovered: %+v", completed)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := rt.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}
