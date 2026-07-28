package hashring

import (
	"fmt"
	"hash/fnv"
	"sort"
	"sync"
)

type vnode struct {
	nodeID string
	hash   uint32
}

type HashRing struct {
	vnodes []*vnode
	// number of vnodes any individual node is divided into
	vnodeCount int
	mu         sync.RWMutex
}

// VNode is a read-only view of a single vnode's position on the ring.
type VNode struct {
	NodeID string
	Hash   uint32
}

// HashKey returns the fnv32a hash of key, using the same algorithm the ring
// uses internally. Exported so callers can compute where a key would fall
// on the ring without duplicating the hashing logic.
func HashKey(key string) uint32 {
	hashFn := fnv.New32a()
	hashFn.Write([]byte(key))
	return hashFn.Sum32()
}

func New(vnodeCount int) *HashRing {
	return &HashRing{
		vnodes:     []*vnode{},
		vnodeCount: vnodeCount,
	}
}

// AddNode take the nodeID and adds it to the ring.
// Adding a node involves splitting it into some number of
// vnodes, appending the entries to the vnode slice, and re-sorting by hash.
func (c *HashRing) AddNode(nodeID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hashFn := fnv.New32a()
	for i := 0; i < c.vnodeCount; i++ {
		nodeKey := fmt.Sprintf("%v-%v", nodeID, i)
		hashFn.Reset()
		hashFn.Write([]byte(nodeKey))
		vNode := &vnode{
			nodeID: nodeID,
			hash:   hashFn.Sum32(),
		}
		c.vnodes = append(c.vnodes, vNode)
	}
	sort.Slice(c.vnodes, func(i, j int) bool {
		return c.vnodes[i].hash < c.vnodes[j].hash
	})
}

// RemoveNode iterates the current vnode slice and only appends entries
// that dont match the removed node to the new slice. Then replaces the slice.
func (c *HashRing) RemoveNode(nodeID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	filteredVNodes := []*vnode{}
	for i, n := range c.vnodes {
		if n.nodeID == nodeID {
			continue
		}
		filteredVNodes = append(filteredVNodes, c.vnodes[i])
	}
	c.vnodes = filteredVNodes
}

// GetNode takes a key and hashes it, finds the place on the ring where the
// hash is >= some vnode, and returns that vnodes actual nodeID
// [0, 20, 455, 800, 23000], hashedKey = 859
// [f, f, f, f, t]
func (c *HashRing) GetNode(key string) (string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.vnodes) == 0 {
		return "", fmt.Errorf("hash ring is empty; add nodes first")
	}
	hashedKey := HashKey(key)

	idx := sort.Search(len(c.vnodes), func(i int) bool {
		return c.vnodes[i].hash >= hashedKey
	})
	if idx == len(c.vnodes) {
		return c.vnodes[0].nodeID, nil
	}
	return c.vnodes[idx].nodeID, nil
}

// Snapshot returns a read-only copy of every vnode currently on the ring,
// sorted by hash. Intended for callers (e.g. a dashboard) that need to
// enumerate ring state without reaching into unexported fields.
func (c *HashRing) Snapshot() []VNode {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]VNode, len(c.vnodes))
	for i, v := range c.vnodes {
		out[i] = VNode{NodeID: v.nodeID, Hash: v.hash}
	}
	return out
}
