package main

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"dist-systs/hashring"
)

type simParams struct {
	StartNodes        int `json:"startNodes"`
	MaxNodes          int `json:"maxNodes"`
	KeyRange          int `json:"keyRange"`
	LookupsPerNodeAdd int `json:"lookupsPerNodeAdd"`
	TickMs            int `json:"tickMs"`
}

// normalize validates required fields and fills in/clamps optional ones.
func (p simParams) normalize() (simParams, error) {
	if p.MaxNodes < 1 {
		return p, fmt.Errorf("maxNodes must be >= 1")
	}
	if p.KeyRange < 1 {
		return p, fmt.Errorf("keyRange must be >= 1")
	}
	if p.LookupsPerNodeAdd < 1 {
		return p, fmt.Errorf("lookupsPerNodeAdd must be >= 1")
	}
	if p.StartNodes == 0 {
		p.StartNodes = 1
	}
	if p.StartNodes < 1 {
		return p, fmt.Errorf("startNodes must be >= 1")
	}
	if p.StartNodes > p.MaxNodes {
		return p, fmt.Errorf("startNodes must be <= maxNodes")
	}
	if p.TickMs == 0 {
		p.TickMs = 250
	}
	if p.TickMs < 20 {
		p.TickMs = 20
	}
	if p.TickMs > 5000 {
		p.TickMs = 5000
	}
	return p, nil
}

// nodeNamer hands out unique, randomly-suffixed node IDs for a single
// simulation run so successive runs (and successive nodes within a run)
// don't produce visually-monotonic names like sim-node-1, sim-node-2, ...
type nodeNamer struct {
	used map[string]struct{}
}

func newNodeNamer() *nodeNamer {
	return &nodeNamer{used: make(map[string]struct{})}
}

func (n *nodeNamer) next() string {
	for {
		candidate := fmt.Sprintf("sim-node-%06x", rand.Uint32()&0xFFFFFF)
		if _, exists := n.used[candidate]; !exists {
			n.used[candidate] = struct{}{}
			return candidate
		}
	}
}

type simStatusMsg struct {
	Running bool       `json:"running"`
	Params  *simParams `json:"params,omitempty"`
}

// simulation tracks the concurrency state of the single, global, server-side
// simulation run. Only one may run at a time.
type simulation struct {
	mu      sync.Mutex
	running bool
	params  simParams
	cancel  context.CancelFunc
}

func (s *simulation) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// status returns nil if no simulation is running, otherwise the running
// params — used to bring late-joining SSE clients up to speed.
func (s *simulation) status() *simStatusMsg {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return nil
	}
	params := s.params
	return &simStatusMsg{Running: true, Params: &params}
}

// runSimulation resets the ring to params.StartNodes randomly-named nodes and
// ramps it up to params.MaxNodes, adding one node every
// params.LookupsPerNodeAdd lookups, while continuously looking up
// uniformly-random keys from a user:N range. It keeps running in steady-state
// (lookups only) once MaxNodes is reached, until ctx is canceled.
func (srv *server) runSimulation(ctx context.Context, params simParams) {
	defer func() {
		srv.sim.mu.Lock()
		srv.sim.running = false
		srv.sim.cancel = nil
		srv.sim.mu.Unlock()
		srv.hub.Publish(sseFrame("simStatus", mustMarshal(simStatusMsg{Running: false})))
	}()

	for _, nodeID := range srv.buildRingState().Nodes {
		srv.ring.RemoveNode(nodeID)
	}
	namer := newNodeNamer()
	nodesAdded := 0
	for i := 0; i < params.StartNodes; i++ {
		srv.ring.AddNode(namer.next())
		nodesAdded++
	}
	srv.hub.Publish(sseFrame("ring", mustMarshal(srv.buildRingState())))

	ticker := time.NewTicker(time.Duration(params.TickMs) * time.Millisecond)
	defer ticker.Stop()

	lookupsSinceAdd := 0
	seq := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Sampled uniformly at random rather than walked sequentially:
			// FNV-1a on strings that differ only in their last digit produces
			// hashes that step through the space in small, correlated
			// increments, so a sequential walk clusters long runs of keys
			// onto whichever single node currently owns that neighborhood.
			key := fmt.Sprintf("user:%d", rand.Intn(params.KeyRange))
			nodeID, err := srv.ring.GetNode(key)
			if err != nil {
				continue
			}
			seq++
			srv.hub.Publish(sseFrame("lookup", mustMarshal(map[string]any{
				"key":    key,
				"hash":   hashring.HashKey(key),
				"nodeID": nodeID,
				"seq":    seq,
			})))

			lookupsSinceAdd++
			if lookupsSinceAdd >= params.LookupsPerNodeAdd && nodesAdded < params.MaxNodes {
				nodesAdded++
				srv.ring.AddNode(namer.next())
				lookupsSinceAdd = 0
				srv.hub.Publish(sseFrame("ring", mustMarshal(srv.buildRingState())))
			}
		}
	}
}
