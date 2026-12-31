package main

import (
	"context"
	"fmt"
	"time"

	"github.com/aecorin/aecorin/pkg/scheduler"
)

type worker struct {
	name, prefix string
	delay        time.Duration
}

func (w worker) Name() string { return w.name }
func (w worker) Execute(ctx context.Context, task scheduler.Subtask) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(w.delay):
		return w.prefix + task.Input, nil
	}
}

func main() {
	registry := scheduler.NewWorkerRegistry()
	must(registry.Register(worker{name: "researcher", prefix: "研究结果：", delay: 120 * time.Millisecond}))
	must(registry.Register(worker{name: "analyst", prefix: "分析结果：", delay: 80 * time.Millisecond}))
	must(registry.Register(worker{name: "writer", prefix: "整理结果：", delay: 50 * time.Millisecond}))

	planner := scheduler.StaticPlanner{Steps: []scheduler.Subtask{
		{ID: "task-01", Title: "收集资料", Description: "收集 Go Multi-Agent 的通信模式", Worker: "researcher"},
		{ID: "task-02", Title: "分析架构", Description: "分析 Scheduler 与 Worker Pool 的架构", Worker: "analyst"},
		{ID: "task-03", Title: "整理方案", Description: "整理可落地的工程实现方案", Worker: "writer"},
	}}
	engine, err := scheduler.New(planner, registry, scheduler.TextAggregator{}, scheduler.Options{MaxConcurrency: 2})
	must(err)
	supervisor, err := scheduler.NewSupervisor(engine)
	must(err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	report, err := supervisor.Run(ctx, scheduler.Request{ID: "aecorin-demo-001", Goal: "设计 Go Multi-Agent Scheduler", Input: "构建可扩展的多 Agent 协作系统"})
	must(err)
	fmt.Printf("完成 %d 个子任务\n%s\n", len(report.Results), report.Summary)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
