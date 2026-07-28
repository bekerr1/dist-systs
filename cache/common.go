package cache

type entry[K comparable, V any] struct {
	key   K
	value V
}

type listNode[K comparable, V any] struct {
	entry     *entry[K, V]
	prev      *listNode[K, V]
	next      *listNode[K, V]
	frequency int
}

func newListNode[K comparable, V any]() *listNode[K, V] {
	return &listNode[K, V]{}
}

// add takes the node, puts it after the existing node
// and handles both nodes Next and Prev
func add[K comparable, V any](existing, node *listNode[K, V]) {
	cur := existing.next
	existing.next = node
	node.prev = existing
	node.next = cur
	cur.prev = node
}

// remove clears the current node from the list
func remove[K comparable, V any](node *listNode[K, V]) {
	node.next.prev = node.prev
	node.prev.next = node.next
	node.prev, node.next = nil, nil
}
