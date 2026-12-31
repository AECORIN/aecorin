package mesh

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTwoIndependentNodesCommunicateOverHTTP(t *testing.T) {
	var nodeA, nodeB *Node
	nodeA, _ = NewNode(Identity{ID: "agent-a", Name: "Planner"}, "", func(ctx context.Context, msg Message) ([]byte, error) {
		return []byte("unexpected request to A"), nil
	}, Options{})
	nodeB, _ = NewNode(Identity{ID: "agent-b", Name: "Researcher"}, "", func(ctx context.Context, msg Message) ([]byte, error) {
		if msg.Type != "research.request" {
			t.Errorf("unexpected message type: %s", msg.Type)
		}
		return []byte("research completed: " + string(msg.Payload)), nil
	}, Options{})
	serverA := httptest.NewServer(nodeA)
	defer serverA.Close()
	serverB := httptest.NewServer(nodeB)
	defer serverB.Close()
	nodeA.endpoint, nodeB.endpoint = serverA.URL, serverB.URL
	if err := nodeA.RegisterPeer(nodeB.Identity(), serverB.URL); err != nil {
		t.Fatal(err)
	}
	if err := nodeB.RegisterPeer(nodeA.Identity(), serverA.URL); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := nodeA.Send(ctx, "agent-b", "research.request", []byte("Go Multi-Agent networking"))
	if err != nil {
		t.Fatal(err)
	}
	if result.From != "agent-b" || !strings.Contains(string(result.Payload), "Go Multi-Agent") {
		t.Fatalf("unexpected response: %+v", result)
	}
}

func TestHeartbeatRegistersRemotePeer(t *testing.T) {
	a, _ := NewNode(Identity{ID: "a"}, "", func(context.Context, Message) ([]byte, error) { return nil, nil }, Options{})
	b, _ := NewNode(Identity{ID: "b"}, "", func(context.Context, Message) ([]byte, error) { return nil, nil }, Options{})
	serverA, serverB := httptest.NewServer(a), httptest.NewServer(b)
	defer serverA.Close()
	defer serverB.Close()
	a.endpoint, b.endpoint = serverA.URL, serverB.URL
	if err := a.RegisterPeer(b.Identity(), serverB.URL); err != nil {
		t.Fatal(err)
	}
	if err := a.Heartbeat(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	peer, err := b.Registry().Get("a")
	if err != nil || peer.Endpoint != serverA.URL {
		t.Fatalf("heartbeat did not register peer: %+v, %v", peer, err)
	}
}

func TestSendHonorsContextTimeout(t *testing.T) {
	b, _ := NewNode(Identity{ID: "slow"}, "", func(ctx context.Context, msg Message) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, Options{RequestTimeout: time.Second})
	server := httptest.NewServer(b)
	defer server.Close()
	a, _ := NewNode(Identity{ID: "sender"}, "", func(context.Context, Message) ([]byte, error) { return nil, nil }, Options{})
	if err := a.RegisterPeer(b.Identity(), server.URL); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := a.Send(ctx, "slow", "work", []byte("wait"))
	if err == nil || (!errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline exceeded")) {
		t.Fatalf("expected deadline error, got %v", err)
	}
}

func TestExpiredPeerIsNotRoutable(t *testing.T) {
	registry := NewRegistry(5 * time.Millisecond)
	if err := registry.Register(Identity{ID: "peer"}, "http://127.0.0.1:1234"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := registry.Get("peer"); !errors.Is(err, ErrPeerExpired) {
		t.Fatalf("expected ErrPeerExpired, got %v", err)
	}
	if removed := registry.RemoveExpired(time.Now()); len(removed) != 1 {
		t.Fatalf("expected one expired peer removed, got %v", removed)
	}
}
