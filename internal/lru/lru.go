// Package lru 提供泛型 LRU 缓存，供剪贴板文件引用表与 UI 图片缓存复用（可选字节预算约束）。
package lru

import (
	"container/list"
	"sync"
)

type entry[K comparable, V any] struct {
	key K
	val V
}

// Cache 线程安全 LRU：按最近使用淘汰，可选同时受条数与字节预算双上限约束。
type Cache[K comparable, V any] struct {
	mu sync.Mutex
	// order 尾部为最近访问、头部为最久未用，淘汰一律取头部
	order    *list.List
	entries  map[K]*list.Element
	max      int
	maxBytes int64
	size     func(V) int64
	weighted bool
	bytes    int64
}

// New 创建仅按条数限容的缓存（不启用字节预算）。
func New[K comparable, V any](max int) *Cache[K, V] {
	return NewWeighted[K, V](max, 0, nil)
}

// NewWeighted 创建双上限缓存；仅当 maxBytes>0 且 size!=nil 才启用字节记账与淘汰。max<=0 按零容量处理（Put 后立即清空）。
func NewWeighted[K comparable, V any](max int, maxBytes int64, size func(V) int64) *Cache[K, V] {
	return &Cache[K, V]{
		max:      max,
		maxBytes: maxBytes,
		size:     size,
		weighted: maxBytes > 0 && size != nil,
		entries:  make(map[K]*list.Element),
		order:    list.New(),
	}
}

// Get 返回值并刷新其为最新使用。
func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var zero V
	el, ok := c.entries[key]
	if !ok {
		return zero, false
	}
	c.order.MoveToBack(el)
	return el.Value.(entry[K, V]).val, true
}

// Put 写入键值（已存在则更新值并刷新为最近访问）并淘汰超限旧项；字节淘汰不会挤掉刚写入的条目。
func (c *Cache[K, V]) Put(key K, val V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.subBytes(el.Value.(entry[K, V]).val)
		el.Value = entry[K, V]{key, val}
		c.order.MoveToBack(el)
	} else {
		c.entries[key] = c.order.PushBack(entry[K, V]{key, val})
	}
	c.addBytes(val)
	for c.overLimit() {
		c.evictOldest()
	}
}

// Reset 清空缓存。
func (c *Cache[K, V]) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[K]*list.Element)
	c.order.Init()
	c.bytes = 0
}

// Len 返回当前条目数。
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Bytes 返回当前计入字节数；未启用字节预算时恒为 0。
func (c *Cache[K, V]) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}

// addBytes/subBytes 增减单条字节记账；未启用字节预算时不记账。调用方须持锁。
func (c *Cache[K, V]) addBytes(val V) {
	if c.weighted {
		c.bytes += c.size(val)
	}
}

func (c *Cache[K, V]) subBytes(val V) {
	if c.weighted {
		c.bytes -= c.size(val)
	}
}

// overLimit 判定是否超条数或字节上限；刚写入的单条不会被字节预算挤掉。调用方须持锁。
func (c *Cache[K, V]) overLimit() bool {
	if c.order.Len() == 0 {
		return false
	}
	if c.order.Len() > c.max {
		return true
	}
	return c.weighted && c.bytes > c.maxBytes && c.order.Len() > 1
}

// evictOldest 摘除头部条目并回退其字节，调用方须持锁且缓存非空。
func (c *Cache[K, V]) evictOldest() {
	oldest := c.order.Front()
	e := oldest.Value.(entry[K, V])
	c.order.Remove(oldest)
	delete(c.entries, e.key)
	c.subBytes(e.val)
}
