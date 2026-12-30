package mesh

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Registry struct {
	mu    sync.RWMutex
	peers map[string]Peer
	ttl   time.Duration
}

func NewRegistry(ttl time.Duration) *Registry {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &Registry{peers: make(map[string]Peer), ttl: ttl}
}

func (r *Registry) Register(identity Identity, endpoint string) error {
	identity.ID = strings.TrimSpace(identity.ID)
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if identity.ID == "" {
		return errors.New("peer identity id is required")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid peer endpoint %q: expected http(s) URL", endpoint)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.peers[identity.ID] = Peer{Identity: identity, Endpoint: endpoint, LastSeen: time.Now().UTC()}
	return nil
}

func (r *Registry) Touch(identity Identity, endpoint string) error {
	if err := r.Register(identity, endpoint); err != nil {
		return err
	}
	return nil
}

func (r *Registry) Get(id string) (Peer, error) {
	r.mu.RLock()
	peer, ok := r.peers[id]
	r.mu.RUnlock()
	if !ok {
		return Peer{}, fmt.Errorf("%w: %s", ErrPeerNotFound, id)
	}
	if time.Since(peer.LastSeen) > r.ttl {
		return Peer{}, fmt.Errorf("%w: %s", ErrPeerExpired, id)
	}
	return peer, nil
}

func (r *Registry) List() []Peer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	peers := make([]Peer, 0, len(r.peers))
	for _, peer := range r.peers {
		peers = append(peers, peer)
	}
	return peers
}

func (r *Registry) RemoveExpired(now time.Time) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var removed []string
	for id, peer := range r.peers {
		if now.Sub(peer.LastSeen) > r.ttl {
			delete(r.peers, id)
			removed = append(removed, id)
		}
	}
	return removed
}
