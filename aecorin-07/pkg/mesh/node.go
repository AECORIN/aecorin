package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Options struct {
	RequestTimeout time.Duration
	HeartbeatTTL   time.Duration
	MaxBodyBytes   int64
}

type Node struct {
	identity Identity
	endpoint string
	registry *Registry
	handler  Handler
	client   *http.Client
	maxBody  int64
}

func NewNode(identity Identity, endpoint string, handler Handler, options Options) (*Node, error) {
	identity.ID = strings.TrimSpace(identity.ID)
	if identity.ID == "" {
		return nil, errors.New("agent identity id is required")
	}
	if handler == nil {
		return nil, errors.New("message handler is required")
	}
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint != "" {
		if err := validateEndpoint(endpoint); err != nil {
			return nil, err
		}
	}
	if options.RequestTimeout <= 0 {
		options.RequestTimeout = 5 * time.Second
	}
	if options.HeartbeatTTL <= 0 {
		options.HeartbeatTTL = 30 * time.Second
	}
	if options.MaxBodyBytes <= 0 {
		options.MaxBodyBytes = 1 << 20
	}
	return &Node{identity: identity, endpoint: endpoint, registry: NewRegistry(options.HeartbeatTTL), handler: handler,
		client: &http.Client{Timeout: options.RequestTimeout}, maxBody: options.MaxBodyBytes}, nil
}

func (n *Node) Identity() Identity  { return n.identity }
func (n *Node) Registry() *Registry { return n.registry }

func (n *Node) RegisterPeer(identity Identity, endpoint string) error {
	if identity.ID == n.identity.ID {
		return errors.New("cannot register this node as its own peer")
	}
	return n.registry.Register(identity, endpoint)
}

func (n *Node) Send(ctx context.Context, to, messageType string, payload []byte) (MessageResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, n.client.Timeout)
		defer cancel()
	}
	if strings.TrimSpace(messageType) == "" {
		return MessageResult{}, errors.New("message type is required")
	}
	peer, err := n.registry.Get(to)
	if err != nil {
		return MessageResult{}, err
	}
	id, err := newMessageID()
	if err != nil {
		return MessageResult{}, err
	}
	message := Message{ID: id, From: n.identity, To: to, Type: messageType, Payload: append([]byte(nil), payload...), CreatedAt: time.Now().UTC()}
	if deadline, ok := ctx.Deadline(); ok {
		message.Deadline = deadline
	}
	body, err := json.Marshal(message)
	if err != nil {
		return MessageResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peer.Endpoint+MessagePath, bytes.NewReader(body))
	if err != nil {
		return MessageResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return MessageResult{}, fmt.Errorf("send message to %s: %w", to, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return MessageResult{}, fmt.Errorf("peer %s returned HTTP %d: %s", to, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var result MessageResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, n.maxBody)).Decode(&result); err != nil {
		return MessageResult{}, fmt.Errorf("decode peer response: %w", err)
	}
	if result.Error != "" {
		return result, errors.New(result.Error)
	}
	return result, nil
}

func (n *Node) Heartbeat(ctx context.Context, peerID string) error {
	peer, err := n.registry.Get(peerID)
	if err != nil {
		return err
	}
	if n.endpoint == "" {
		return errors.New("this node endpoint is required to send heartbeats")
	}
	body, err := json.Marshal(Heartbeat{Identity: n.identity, Endpoint: n.endpoint})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peer.Endpoint+HeartbeatPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("heartbeat %s: %w", peerID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("heartbeat %s returned HTTP %d: %s", peerID, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	// A successful heartbeat also refreshes this node's view of the peer.
	return n.registry.Touch(peer.Identity, peer.Endpoint)
}

// StartHeartbeats periodically refreshes all known peers until ctx is canceled.
func (n *Node) StartHeartbeats(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for _, peer := range n.registry.List() {
					heartbeatCtx, cancel := context.WithTimeout(ctx, n.client.Timeout)
					_ = n.Heartbeat(heartbeatCtx, peer.Identity.ID)
					cancel()
				}
			}
		}
	}()
}

func (n *Node) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case MessagePath:
		n.handleMessage(w, r)
	case HeartbeatPath:
		n.handleHeartbeat(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (n *Node) handleMessage(w http.ResponseWriter, r *http.Request) {
	var message Message
	if err := n.decode(w, r, &message); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if message.ID == "" || message.From.ID == "" || message.Type == "" {
		http.Error(w, "message id, sender id and type are required", http.StatusBadRequest)
		return
	}
	if message.To != n.identity.ID {
		http.Error(w, ErrWrongTarget.Error(), http.StatusBadRequest)
		return
	}
	if !message.Deadline.IsZero() && time.Now().After(message.Deadline) {
		http.Error(w, context.DeadlineExceeded.Error(), http.StatusGatewayTimeout)
		return
	}
	ctx := r.Context()
	if !message.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, message.Deadline)
		defer cancel()
	}
	payload, err := n.handler(ctx, message)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	writeJSON(w, http.StatusOK, MessageResult{MessageID: message.ID, From: n.identity.ID, Payload: payload})
}

func (n *Node) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	var heartbeat Heartbeat
	if err := n.decode(w, r, &heartbeat); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if heartbeat.Identity.ID == "" || heartbeat.Identity.ID == n.identity.ID {
		http.Error(w, "valid remote identity is required", http.StatusBadRequest)
		return
	}
	if err := n.registry.Touch(heartbeat.Identity, heartbeat.Endpoint); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (n *Node) decode(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, n.maxBody)
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid request body: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func validateEndpoint(endpoint string) error {
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return fmt.Errorf("invalid endpoint %q", endpoint)
	}
	return nil
}

func newMessageID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
