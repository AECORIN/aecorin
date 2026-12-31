package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type Scheduler struct {
	planner    Planner
	workers    *WorkerRegistry
	aggregator Aggregator
	maxWorkers int
}

func New(planner Planner, workers *WorkerRegistry, aggregator Aggregator, options Options) (*Scheduler, error) {
	if planner == nil {
		return nil, errors.New("planner is required")
	}
	if workers == nil {
		return nil, errors.New("worker registry is required")
	}
	if aggregator == nil {
		aggregator = TextAggregator{}
	}
	if options.MaxConcurrency <= 0 {
		options.MaxConcurrency = 4
	}
	return &Scheduler{planner: planner, workers: workers, aggregator: aggregator, maxWorkers: options.MaxConcurrency}, nil
}

// Run plans a request, executes subtasks with bounded concurrency, and aggregates
// every completed result. A worker error is recorded in its Result; it does not
// discard successful sibling results. Context cancellation stops dispatch and
// is returned to the caller.
func (s *Scheduler) Run(ctx context.Context, request Request) (Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if request.ID == "" {
		return Report{}, errors.New("request id is required")
	}
	if request.Goal == "" {
		return Report{}, errors.New("request goal is required")
	}
	if len(s.workers.List()) == 0 {
		return Report{}, ErrNoWorkers
	}
	started := time.Now().UTC()
	subtasks, err := s.planner.Plan(ctx, request)
	if err != nil {
		return Report{}, fmt.Errorf("plan request: %w", err)
	}
	if len(subtasks) == 0 {
		return Report{}, ErrNoSubtasks
	}
	seenIDs := make(map[string]struct{}, len(subtasks))
	for _, task := range subtasks {
		if task.ID == "" {
			return Report{}, errors.New("planner returned subtask without id")
		}
		if _, exists := seenIDs[task.ID]; exists {
			return Report{}, fmt.Errorf("duplicate subtask id: %s", task.ID)
		}
		seenIDs[task.ID] = struct{}{}
		if task.Worker != "" {
			if _, err := s.workers.Get(task.Worker); err != nil {
				return Report{}, fmt.Errorf("subtask %s: %w", task.ID, err)
			}
		}
	}

	jobs := make(chan Subtask)
	results := make(chan Result, len(subtasks))
	workerCount := s.maxWorkers
	if workerCount > len(subtasks) {
		workerCount = len(subtasks)
	}
	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				results <- s.execute(ctx, task)
			}
		}()
	}

	dispatched := 0
	workerNames := s.workers.List()
	for i := range subtasks {
		if subtasks[i].Worker == "" {
			subtasks[i].Worker = workerNames[i%len(workerNames)]
		}
	}
	for _, task := range subtasks {
		select {
		case jobs <- task:
			dispatched++
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			close(results)
			collected := collect(results, subtasks)
			report := Report{RequestID: request.ID, Goal: request.Goal, Results: collected, StartedAt: started, EndedAt: time.Now().UTC()}
			return report, ctx.Err()
		}
	}
	close(jobs)
	wg.Wait()
	close(results)
	collected := collect(results, subtasks)
	if err := ctx.Err(); err != nil {
		return Report{RequestID: request.ID, Goal: request.Goal, Results: collected, StartedAt: started, EndedAt: time.Now().UTC()}, err
	}
	if dispatched != len(subtasks) {
		return Report{}, errors.New("not all subtasks were dispatched")
	}
	summary, err := s.aggregator.Aggregate(ctx, request, collected)
	if err != nil {
		return Report{}, fmt.Errorf("aggregate results: %w", err)
	}
	return Report{RequestID: request.ID, Goal: request.Goal, Results: collected, Summary: summary, StartedAt: started, EndedAt: time.Now().UTC()}, nil
}

func (s *Scheduler) execute(ctx context.Context, task Subtask) (result Result) {
	started := time.Now().UTC()
	workerName := task.Worker
	if workerName == "" {
		workerName = s.workers.List()[0]
	}
	result = Result{SubtaskID: task.ID, Worker: workerName, StartedAt: started}
	defer func() {
		if recovered := recover(); recovered != nil {
			result.Error = fmt.Sprintf("worker panic: %v", recovered)
		}
		result.EndedAt = time.Now().UTC()
		result.Duration = result.EndedAt.Sub(started)
	}()
	worker, err := s.workers.Get(workerName)
	if err == nil {
		result.Output, err = worker.Execute(ctx, task)
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result
}

func collect(results <-chan Result, subtasks []Subtask) []Result {
	byID := make(map[string]Result, len(subtasks))
	for result := range results {
		byID[result.SubtaskID] = result
	}
	collected := make([]Result, 0, len(byID))
	for _, task := range subtasks {
		if result, ok := byID[task.ID]; ok {
			collected = append(collected, result)
		}
	}
	return collected
}
