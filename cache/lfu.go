package cache

import (
	"fmt"
	"math"
	"sync"
)

type LFU[K comparable, V any] struct {
	// capacity is the max data items this LFU cache can hold
	capacity int

	// data is the container for the KV pairs
	data map[K]*listNode[K, V]

	// dataByFrequency gives us O(1) lookup for entries at a frequency
	dataByFrequency map[int]*bucket[K, V]

	// minfrequency tracks the min frequency items have been accessed by.
	minFrequency int

	mu sync.Mutex
}

func NewLFU[K comparable, V any](capacity int) (*LFU[K, V], error) {
	if capacity < 1 {
		return nil, fmt.Errorf("capacity must be >= 1")
	}
	return &LFU[K, V]{
		capacity:        capacity,
		data:            make(map[K]*listNode[K, V]),
		dataByFrequency: make(map[int]*bucket[K, V]),
		minFrequency:    math.MaxInt,
	}, nil
}

func (lfu *LFU[K, V]) Put(key K, value V) {
	lfu.mu.Lock()
	defer lfu.mu.Unlock()

	var (
		n  *listNode[K, V]
		ok bool
	)

	if n, ok = lfu.data[key]; ok {
		n.entry.value = value
		lfu.touch(n)
		return
	}

	// We are at capacity. Take the bucket at the min frequency
	// and remove the tail entry.
	if len(lfu.data) >= lfu.capacity {
		bucket := lfu.dataByFrequency[lfu.minFrequency]
		if bucket.empty() {
			panic("bucket should never be empty here")
		}
		tail := bucket.tail.prev
		remove(tail)
		delete(lfu.data, tail.entry.key)

		// If the bucket is empty, remove the frequency tracking from the map
		if bucket.empty() {
			delete(lfu.dataByFrequency, lfu.minFrequency)
		}
	}

	// Allocate a new entry, list node, and add it to the data.
	// Allocate a new bucket at this nodes frequency if required
	// and add the node to the head. Reset the min frequency for
	// this newly added node.
	entry := &entry[K, V]{key: key, value: value}
	n = &listNode[K, V]{entry: entry, frequency: 1}
	lfu.data[key] = n
	if _, ok := lfu.dataByFrequency[n.frequency]; !ok {
		lfu.dataByFrequency[n.frequency] = newBucket[K, V]()
	}
	head := lfu.dataByFrequency[n.frequency].head
	add(head, n)
	lfu.minFrequency = 1
}

func (lfu *LFU[K, V]) touch(node *listNode[K, V]) {
	oldFreq := node.frequency
	remove(node)
	if h, ok := lfu.dataByFrequency[oldFreq]; ok && h.empty() {
		delete(lfu.dataByFrequency, oldFreq)
		if lfu.minFrequency == oldFreq {
			lfu.minFrequency++
		}
	}
	node.frequency++

	// Check if this frequency exists in the map. If not, we need to allocate
	// a new bucket entry for it. Then, take the head of the new entry
	// and add the node to it.
	if _, ok := lfu.dataByFrequency[node.frequency]; !ok {
		lfu.dataByFrequency[node.frequency] = newBucket[K, V]()
	}
	head := lfu.dataByFrequency[node.frequency].head
	add(head, node)
}

func (lfu *LFU[K, V]) Get(key K) (V, bool) {
	lfu.mu.Lock()
	defer lfu.mu.Unlock()
	if no, exists := lfu.data[key]; exists {
		lfu.touch(no)
		return no.entry.value, true
	}
	var zero V
	return zero, false
}

func (lfu *LFU[K, V]) Remove(key K) {
	lfu.mu.Lock()
	defer lfu.mu.Unlock()

	no, exists := lfu.data[key]
	if !exists {
		return
	}

	freq := no.frequency
	remove(no)
	delete(lfu.data, key)

	bucket, ok := lfu.dataByFrequency[freq]
	if !ok || !bucket.empty() {
		return
	}
	delete(lfu.dataByFrequency, freq)

	// Only the min-frequency bucket emptying can invalidate minFrequency.
	// Unlike touch(), there's no guaranteed "next bucket is freq+1" here
	// since the node was deleted rather than promoted, so we scan forward
	// for the next occupied bucket instead of assuming one exists at freq+1.
	if lfu.minFrequency != freq {
		return
	}
	if len(lfu.data) == 0 {
		lfu.minFrequency = math.MaxInt
		return
	}
	for lfu.minFrequency = freq + 1; ; lfu.minFrequency++ {
		if b, ok := lfu.dataByFrequency[lfu.minFrequency]; ok && !b.empty() {
			break
		}
	}
}

type bucket[K comparable, V any] struct {
	head *listNode[K, V]
	tail *listNode[K, V]
}

func newBucket[K comparable, V any]() *bucket[K, V] {
	h, t := newListNode[K, V](), newListNode[K, V]()
	h.next = t
	t.prev = h
	return &bucket[K, V]{
		head: h,
		tail: t,
	}
}

func (b *bucket[K, V]) empty() bool {
	return b.head.next == b.tail && b.tail.prev == b.head
}
