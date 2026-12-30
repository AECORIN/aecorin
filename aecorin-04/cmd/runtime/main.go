package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	runtimeexample "github.com/aecorin/aecorin/examples/runtime"
	agentruntime "github.com/aecorin/aecorin/pkg/runtime"
)

func main() {
	store, err := agentruntime.NewFileStore("./data/tasks")
	if err != nil {
		log.Fatal(err)
	}
	registry := agentruntime.NewRegistry()
	if err := runtimeexample.Register(registry); err != nil {
		log.Fatal(err)
	}
	rt, err := agentruntime.New(registry, store, agentruntime.Options{Workers: 2})
	if err != nil {
		log.Fatal(err)
	}
	if err := rt.Start(context.Background()); err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := rt.Stop(ctx); err != nil {
			log.Printf("stop runtime: %v", err)
		}
	}()

	task, err := rt.Submit(context.Background(), "text_assistant", "构建一个具备生命周期管理的 Agent Runtime")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("task submitted: %s (%s)\n", task.ID, task.State)

	// Wait for the task or a termination signal. Ctrl+C stops the runtime cleanly.
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, err := rt.Get(context.Background(), task.ID)
		if err != nil {
			log.Fatal(err)
		}
		if current.State.Terminal() {
			fmt.Printf("task state: %s\noutput: %s\n", current.State, current.Output)
			return
		}
		select {
		case <-signalCtx.Done():
			_ = rt.Cancel(context.Background(), task.ID)
			return
		case <-ticker.C:
		}
	}
}
