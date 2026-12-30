package mesh

import (
	"context"
	"errors"
	"time"
)

var (
	ErrPeerNotFound = errors.New("peer not found")
	ErrPeerExpired  = errors.New("peer heartbeat expired")
	ErrWrongTarget  = errors.New("message recipient does not match this agent")
)

const (
	MessagePath   = "/v1/messages"
	HeartbeatPath = "/v1/heartbeat"
)

type Identity struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

type Peer struct {
	Identity Identity  `json:"identity"`
	Endpoint string    `json:"endpoint"`
	LastSeen time.Time `json:"last_seen"`
}

type Message struct {
	ID        string    `json:"id"`
	From      Identity  `json:"from"`
	To        string    `json:"to"`
	Type      string    `json:"type"`
	Payload   []byte    `json:"payload"`
	CreatedAt time.Time `json:"created_at"`
	Deadline  time.Time `json:"deadline,omitempty"`
}

type MessageResult struct {
	MessageID string `json:"message_id"`
	From      string `json:"from"`
	Payload   []byte `json:"payload,omitempty"`
	Error     string `json:"error,omitempty"`
}

type Heartbeat struct {
	Identity Identity `json:"identity"`
	Endpoint string   `json:"endpoint"`
}

type Handler func(context.Context, Message) ([]byte, error)
