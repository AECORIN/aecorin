package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aecorin/aecorin/pkg/mesh"
)

const TaskExecuteMessage = "aecorin.task.execute"

// MeshWorker adapts a remote Agent reachable through the Article 04 mesh Node
// to the local Worker interface.
type MeshWorker struct {
	WorkerName string
	Node       *mesh.Node
	PeerID     string
}

func (w *MeshWorker) Name() string { return w.WorkerName }

func (w *MeshWorker) Execute(ctx context.Context, task Subtask) (string, error) {
	if w.Node == nil || w.PeerID == "" {
		return "", errors.New("mesh node and peer id are required")
	}
	payload, err := json.Marshal(task)
	if err != nil {
		return "", err
	}
	response, err := w.Node.Send(ctx, w.PeerID, TaskExecuteMessage, payload)
	if err != nil {
		return "", err
	}
	var result struct {
		Output string `json:"output"`
	}
	if err := json.Unmarshal(response.Payload, &result); err != nil {
		return "", fmt.Errorf("decode remote worker result: %w", err)
	}
	return result.Output, nil
}

// MeshHandler adapts a Worker into a mesh message handler on the remote Agent.
func MeshHandler(worker Worker) mesh.Handler {
	return func(ctx context.Context, message mesh.Message) ([]byte, error) {
		if message.Type != TaskExecuteMessage {
			return nil, fmt.Errorf("unsupported message type: %s", message.Type)
		}
		var task Subtask
		if err := json.Unmarshal(message.Payload, &task); err != nil {
			return nil, fmt.Errorf("decode subtask: %w", err)
		}
		output, err := worker.Execute(ctx, task)
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Output string `json:"output"`
		}{Output: output})
	}
}
