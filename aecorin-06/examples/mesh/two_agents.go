package meshexample

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/aecorin/aecorin/pkg/mesh"
)

// Run starts two independent HTTP Agent nodes and sends a real network message.
func Run(ctx context.Context) error {
	listenerA, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listenerA.Close()
	listenerB, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listenerB.Close()
	plannerEndpoint, researcherEndpoint := "http://"+listenerA.Addr().String(), "http://"+listenerB.Addr().String()

	planner, err := mesh.NewNode(mesh.Identity{ID: "planner-01", Name: "Planner"}, plannerEndpoint, func(_ context.Context, message mesh.Message) ([]byte, error) {
		return []byte("Planner received: " + string(message.Payload)), nil
	}, mesh.Options{})
	if err != nil {
		return err
	}
	researcher, err := mesh.NewNode(mesh.Identity{ID: "researcher-01", Name: "Researcher"}, researcherEndpoint, func(_ context.Context, message mesh.Message) ([]byte, error) {
		return []byte("Research result for: " + string(message.Payload)), nil
	}, mesh.Options{})
	if err != nil {
		return err
	}

	serverA, serverB := &http.Server{Handler: planner}, &http.Server{Handler: researcher}
	go func() { _ = serverA.Serve(listenerA) }()
	go func() { _ = serverB.Serve(listenerB) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = serverA.Shutdown(shutdownCtx)
		_ = serverB.Shutdown(shutdownCtx)
	}()

	if err := planner.RegisterPeer(researcher.Identity(), researcherEndpoint); err != nil {
		return err
	}
	if err := researcher.RegisterPeer(planner.Identity(), plannerEndpoint); err != nil {
		return err
	}
	if err := planner.Heartbeat(ctx, "researcher-01"); err != nil {
		return err
	}
	result, err := planner.Send(ctx, "researcher-01", "research.request", []byte("Go Multi-Agent communication"))
	if err != nil {
		return err
	}
	fmt.Printf("response from %s: %s\n", result.From, result.Payload)
	return nil
}
