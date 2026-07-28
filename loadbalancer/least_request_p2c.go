package loadbalancer

import (
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
)

type Picker struct {
	backend *Backend
	once    sync.Once
}

func (p *Picker) Backend() *Backend {
	return p.backend
}

func (p *Picker) Done() {
	p.once.Do(func() {
		p.backend.load.Add(-1)
	})
}

type Backend struct {
	load     atomic.Int64
	Endpoint string
}

type P2C struct {
	backends []*Backend
	//backends atomic.Pointer[[]*Backend] // vs atomic version

	mu sync.RWMutex
}

func NewP2C() *P2C {
	return &P2C{
		backends: []*Backend{},
	}
}

func (lb *P2C) AddBackend(b *Backend) {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	lb.backends = append(lb.backends, b)
}

func (lb *P2C) RemoveBackend(endpoint string) {
	lb.mu.Lock()
	defer lb.mu.Unlock()

	for i, b := range lb.backends {
		if b.Endpoint == endpoint {
			last := len(lb.backends) - 1
			lb.backends[i] = lb.backends[last]
			lb.backends[last] = nil // let GC reclaim it
			lb.backends = lb.backends[:last]
			return
		}
	}
}

func (lb *P2C) SelectBackend() (*Picker, error) {
	backend, err := lb.p2c()
	if err != nil {
		return nil, err
	}
	backend.load.Add(1)
	return &Picker{backend: backend}, nil
}

func (lb *P2C) p2c() (*Backend, error) {
	lb.mu.RLock()
	defer lb.mu.RUnlock()
	n := len(lb.backends)
	switch n {
	case 0:
		return nil, fmt.Errorf("no backends exist")
	case 1:
		return lb.backends[0], nil
	}

	idx1 := rand.Intn(n)
	idx2 := rand.Intn(n - 1)
	if idx2 >= idx1 {
		idx2++
	}

	if lb.backends[idx1].load.Load() <= lb.backends[idx2].load.Load() {
		return lb.backends[idx1], nil
	}
	return lb.backends[idx2], nil
}
