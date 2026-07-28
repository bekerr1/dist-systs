package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"dist-systs/hashring"
)

type vnodeJSON struct {
	NodeID string `json:"nodeID"`
	Hash   uint32 `json:"hash"`
}

type ringState struct {
	VNodeCount int         `json:"vnodeCount"`
	VNodes     []vnodeJSON `json:"vnodes"`
	Nodes      []string    `json:"nodes"`
}

type server struct {
	ring       *hashring.HashRing
	vnodeCount int
	hub        *Hub
	sim        *simulation
}

func (s *server) buildRingState() ringState {
	snap := s.ring.Snapshot()
	vnodes := make([]vnodeJSON, len(snap))
	seen := map[string]struct{}{}
	nodes := []string{}
	for i, v := range snap {
		vnodes[i] = vnodeJSON{NodeID: v.NodeID, Hash: v.Hash}
		if _, ok := seen[v.NodeID]; !ok {
			seen[v.NodeID] = struct{}{}
			nodes = append(nodes, v.NodeID)
		}
	}
	sort.Strings(nodes)
	return ringState{VNodeCount: s.vnodeCount, VNodes: vnodes, Nodes: nodes}
}

func (s *server) handleGetRing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.buildRingState())
}

func (s *server) handlePostNode(w http.ResponseWriter, r *http.Request) {
	if s.sim.isRunning() {
		http.Error(w, "cannot modify nodes while a simulation is running; stop it first", http.StatusConflict)
		return
	}
	var body struct {
		NodeID string `json:"nodeID"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.NodeID == "" {
		http.Error(w, "nodeID is required", http.StatusBadRequest)
		return
	}
	s.ring.AddNode(body.NodeID)
	state := s.buildRingState()
	s.hub.Publish(sseFrame("ring", mustMarshal(state)))
	writeJSON(w, state)
}

func (s *server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	if s.sim.isRunning() {
		http.Error(w, "cannot modify nodes while a simulation is running; stop it first", http.StatusConflict)
		return
	}
	nodeID := r.PathValue("nodeID")
	if nodeID == "" {
		http.Error(w, "nodeID is required", http.StatusBadRequest)
		return
	}
	s.ring.RemoveNode(nodeID)
	state := s.buildRingState()
	s.hub.Publish(sseFrame("ring", mustMarshal(state)))
	writeJSON(w, state)
}

func (s *server) handleLookup(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if key == "" {
		http.Error(w, "key query param is required", http.StatusBadRequest)
		return
	}
	nodeID, err := s.ring.GetNode(key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{
		"key":    key,
		"hash":   hashring.HashKey(key),
		"nodeID": nodeID,
	})
}

func (s *server) handleSimulateStart(w http.ResponseWriter, r *http.Request) {
	var body simParams
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	params, err := body.normalize()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.sim.mu.Lock()
	if s.sim.running {
		s.sim.mu.Unlock()
		http.Error(w, "simulation already running", http.StatusConflict)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.sim.running = true
	s.sim.params = params
	s.sim.cancel = cancel
	s.sim.mu.Unlock()

	s.hub.Publish(sseFrame("simStatus", mustMarshal(simStatusMsg{Running: true, Params: &params})))
	go s.runSimulation(ctx, params)

	writeJSON(w, map[string]any{"status": "started", "params": params})
}

func (s *server) handleSimulateStop(w http.ResponseWriter, _ *http.Request) {
	s.sim.mu.Lock()
	cancel := s.sim.cancel
	running := s.sim.running
	s.sim.mu.Unlock()
	if !running || cancel == nil {
		http.Error(w, "no simulation running", http.StatusConflict)
		return
	}
	cancel()
	writeJSON(w, map[string]any{"status": "stopping"})
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := s.hub.Subscribe()
	defer s.hub.Unsubscribe(ch)

	w.Write(sseFrame("ring", mustMarshal(s.buildRingState())))
	if status := s.sim.status(); status != nil {
		w.Write(sseFrame("simStatus", mustMarshal(status)))
	}
	flusher.Flush()

	for {
		select {
		case payload, ok := <-ch:
			if !ok {
				return
			}
			w.Write(payload)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func sseFrame(event string, payload []byte) []byte {
	return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", event, payload)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
