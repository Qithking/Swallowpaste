// Package lru 通用线程安全 LRU 缓存：Get/Put 均刷新访问序，超上限淘汰最久未访问条目。
// 供 clipboard（文件引用路径解析）与 ui（图片二进制）两处复用，消除重复实现。
package lru

import (
	"container/list"
	"sync"
)

// Cache 泛型 LRU 缓存，max 为条目数上限（Put 超限时淘汰链表头部最旧条目）。
type Cache[K comparable, V any] struct {
	mu      sync.Mutex
	max     int
	entries map[K]*list.Element
	order   *list.List // 尾部最近访问，头部最旧待淘汰；元素值为 entry[K, V]
}

type entry[K comparable, V any] struct {
	key K
	val V
}

// New 创建上限为 max 的缓存；max<=0 时按零容量处理（Put 后立即淘汰，不留条目）。
func New[K comparable, V any](max int) *Cache[K, V] {
	return &Cache[K, V]{
		max:     max,
		entries: make(map[K]*list.Element),
		order:   list.New(),
	}
}

// Get 查询缓存，命中时刷新访问序。
func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	c.order.MoveToBack(el)
	return el.Value.(entry[K, V]).val, true
}

// Put 写入缓存（已存在时更新值并刷新访问序），超上限时淘汰最久未访问条目。
func (c *Cache[K, V]) Put(key K, val V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.order.MoveToBack(el)
		el.Value = entry[K, V]{key, val}
		return
	}
	c.entries[key] = c.order.PushBack(entry[K, V]{key, val})
	// 下限保护：即使 max<=0 也至多淘汰到空链表即停止，避免对空链表 Front()/Remove(nil)。
	for c.order.Len() > 0 && c.order.Len() > c.max {
		oldest := c.order.Front()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(entry[K, V]).key)
	}
}

// Len 返回当前条目数。
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Reset 清空全部条目。
func (c *Cache[K, V]) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[K]*list.Element)
	c.order.Init()
}
