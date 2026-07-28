package cache

import (
	"fmt"
	"sync"
)

type LRU[K comparable, V any] struct {
	// capacity is the max data items this LRU cache can hold
	capacity int

	// data is the container for the KV pairs
	data map[K]*listNode[K, V]

	// head and tail are the double linked list holding the least
	// recently used entries at the head and tail.
	// New entries go on the head. Tail entries get removed at capacity.
	head *listNode[K, V]
	tail *listNode[K, V]

	mu sync.Mutex
}

func NewLRU[K comparable, V any](capacity int) (*LRU[K, V], error) {
	if capacity < 1 {
		return nil, fmt.Errorf("capacity must be >= 1")
	}
	lruListHead := newListNode[K, V]()
	lruListTail := newListNode[K, V]()
	lruListHead.next = lruListTail
	lruListTail.prev = lruListHead

	return &LRU[K, V]{
		capacity: capacity,
		data:     make(map[K]*listNode[K, V]),
		head:     lruListHead,
		tail:     lruListTail,
	}, nil
}

func (lru *LRU[K, V]) Add(key K, value V) {
	lru.mu.Lock()
	defer lru.mu.Unlock()
	// key already exists. Capacity will not increase.
	// Update the value and the recency component and return.
	if n, ok := lru.data[key]; ok {
		n.entry.value = value
		remove(n)
		add(lru.head, n)
		return
	}

	if len(lru.data) >= lru.capacity {
		least := lru.tail.prev
		remove(least)
		delete(lru.data, least.entry.key)
	}

	entry := &entry[K, V]{key: key, value: value}
	n := &listNode[K, V]{entry: entry}
	lru.data[key] = n
	add(lru.head, n)
}

func (lru *LRU[K, V]) Get(key K) (V, bool) {
	lru.mu.Lock()
	defer lru.mu.Unlock()
	if no, exists := lru.data[key]; exists {
		remove(no)
		add(lru.head, no)
		return no.entry.value, true
	}
	var zero V
	return zero, false
}

func (lru *LRU[K, V]) Remove(key K) {
	lru.mu.Lock()
	defer lru.mu.Unlock()
	if len(lru.data) == 0 {
		return
	}

	if no, exists := lru.data[key]; exists {
		remove(no)
		delete(lru.data, no.entry.key)
	}
}
