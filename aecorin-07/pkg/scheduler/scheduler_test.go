package scheduler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aecorin/aecorin/pkg/mesh"
)

type testWorker struct {
	name   string
	active *int32
	peak   *int32
	delay  time.Duration
	fail   bool
}

func (w testWorker) Name() string { return w.name }
func (w testWorker) Execute(ctx context.Context, task Subtask) (string, error) {
	if w.active != nil {
		n := atomic.AddInt32(w.active, 1)
		for {
			old := atomic.LoadInt32(w.peak)
			if n <= old || atomic.CompareAndSwapInt32(w.peak, old, n) {
				break
			}
		}
		defer atomic.AddInt32(w.active, -1)
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(w.delay):
	}
	if w.fail {
		return "", errors.New("simulated worker failure")
	}
	return fmt.Sprintf("%s:%s", w.name, task.Input), nil
}

func TestSchedulerSplitsAndRunsWithConcurrencyLimit(t *testing.T) {
	var active, peak int32
	registry := NewWorkerRegistry()
	for _, name := range []string{"worker-a", "worker-b", "worker-c"} {
		if err := registry.Register(testWorker{name: name, active: &active, peak: &peak, delay: 30 * time.Millisecond}); err != nil {
			t.Fatal(err)
		}
	}
	steps := make([]Subtask, 7)
	for i := range steps {
		steps[i] = Subtask{ID: fmt.Sprintf("sub-%d", i), Input: fmt.Sprintf("input-%d", i)}
	}
	engine, err := New(StaticPlanner{Steps: steps}, registry, TextAggregator{}, Options{MaxConcurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	report, err := engine.Run(context.Background(), Request{ID: "req-1", Goal: "test planning"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != len(steps) {
		t.Fatalf("got %d results, want %d", len(report.Results), len(steps))
	}
	if got := atomic.LoadInt32(&peak); got > 2 || got < 2 {
		t.Fatalf("peak concurrency = %d, want exactly 2", got)
	}
	if report.Results[0].SubtaskID != "sub-0" || report.Results[6].SubtaskID != "sub-6" {
		t.Fatalf("results are not in planner order: %#v", report.Results)
	}
	if report.Summary == "" {
		t.Fatal("expected aggregated summary")
	}
}

func TestSchedulerKeepsSuccessfulResultsWhenWorkerFails(t *testing.T) {
	registry := NewWorkerRegistry()
	_ = registry.Register(testWorker{name: "ok", delay: time.Millisecond})
	_ = registry.Register(testWorker{name: "bad", delay: time.Millisecond, fail: true})
	planner := StaticPlanner{Steps: []Subtask{{ID: "one", Worker: "ok", Input: "A"}, {ID: "two", Worker: "bad", Input: "B"}}}
	engine, _ := New(planner, registry, TextAggregator{}, Options{MaxConcurrency: 2})
	report, err := engine.Run(context.Background(), Request{ID: "req", Goal: "partial result"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 2 || report.Results[0].Output == "" || report.Results[1].Error == "" {
		t.Fatalf("unexpected results: %#v", report.Results)
	}
}

func TestSchedulerHonorsCancellation(t *testing.T) {
	registry := NewWorkerRegistry()
	_ = registry.Register(testWorker{name: "slow", delay: time.Second})
	steps := []Subtask{{ID: "one", Worker: "slow", Input: "A"}, {ID: "two", Worker: "slow", Input: "B"}}
	engine, _ := New(StaticPlanner{Steps: steps}, registry, TextAggregator{}, Options{MaxConcurrency: 1})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := engine.Run(ctx, Request{ID: "cancel", Goal: "cancel me"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded", err)
	}
}

func TestSchedulerUsesRealMeshHTTPForRemoteWorker(t *testing.T) {
	remoteWorker := testWorker{name: "remote-researcher", delay: time.Millisecond}
	var remoteNode *mesh.Node
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { remoteNode.ServeHTTP(w, r) }))
	defer server.Close()
	var err error
	remoteNode, err = mesh.NewNode(mesh.Identity{ID: "remote-agent", Name: "Remote Researcher"}, server.URL, MeshHandler(remoteWorker), mesh.Options{})
	if err != nil {
		t.Fatal(err)
	}

	localNode, err := mesh.NewNode(mesh.Identity{ID: "local-agent", Name: "Supervisor"}, "", func(context.Context, mesh.Message) ([]byte, error) { return nil, nil }, mesh.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := localNode.RegisterPeer(remoteNode.Identity(), server.URL); err != nil {
		t.Fatal(err)
	}

	registry := NewWorkerRegistry()
	if err := registry.Register(&MeshWorker{WorkerName: "remote-researcher", Node: localNode, PeerID: "remote-agent"}); err != nil {
		t.Fatal(err)
	}
	engine, err := New(StaticPlanner{Steps: []Subtask{{ID: "remote-1", Worker: "remote-researcher", Input: "distributed task"}}}, registry, TextAggregator{}, Options{MaxConcurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	report, err := engine.Run(context.Background(), Request{ID: "mesh-req", Goal: "execute on remote agent"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := report.Results[0].Output, "remote-researcher:distributed task"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSupervisorDelegatesToScheduler(t *testing.T) {
	registry := NewWorkerRegistry()
	_ = registry.Register(testWorker{name: "worker", delay: time.Millisecond})
	engine, _ := New(StaticPlanner{Steps: []Subtask{{ID: "one", Input: "hello"}}}, registry, nil, Options{})
	supervisor, err := NewSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := supervisor.Run(context.Background(), Request{ID: "sup", Goal: "supervise"}); err != nil {
		t.Fatal(err)
	}
}
