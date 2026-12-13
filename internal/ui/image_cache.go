package ui

// 图片二进制 LRU 缓存：条目只存 ImageW/ImageH 元数据，图片渲染时按需经 store.GetImage 加载并缓存于此，超上限淘汰最久未访问，避免图片常驻内存。

import "sync"

// imageCacheMax 条目数上限：全量缓存历史图片（约 5MB PNG 量级），
// 打开面板时预加载后滚动全程命中不再空白。
const imageCacheMax = 64

// imageCache 线程安全的图片二进制 LRU 缓存：order 维护访问序（尾部最近）；failed 防止加载失败条目每次重渲染都重复查询 store。
type imageCache struct {
	mu      sync.Mutex
	max     int
	entries map[int64][]byte
	order   []int64
	failed  map[int64]struct{}
}

// newImageCache 创建上限为 max 的缓存。
func newImageCache(max int) *imageCache {
	return &imageCache{
		max:     max,
		entries: make(map[int64][]byte),
		failed:  make(map[int64]struct{}),
	}
}

// get 返回缓存数据并刷新访问序；未命中返回 (nil, false)。
func (c *imageCache) get(id int64) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.entries[id]
	if !ok {
		return nil, false
	}
	c.touchLocked(id)
	return data, true
}

// put 写入缓存并清除失败标记；超上限时淘汰最久未访问的条目。
func (c *imageCache) put(id int64, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[id]; !exists {
		c.order = append(c.order, id)
	}
	c.entries[id] = data
	delete(c.failed, id)
	for len(c.entries) > c.max && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// markFailed 记录加载失败的条目（防止重复查询）。
func (c *imageCache) markFailed(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failed[id] = struct{}{}
}

// hasFailed 报告该条目此前是否加载失败。
func (c *imageCache) hasFailed(id int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.failed[id]
	return ok
}

// size 返回当前缓存条目数（测试断言上限用）。
func (c *imageCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Clear 清空全部条目与失败标记（面板隐藏时调用，图片不再驻留内存，下次显示按需重载）。
func (c *imageCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[int64][]byte)
	c.order = c.order[:0]
	c.failed = make(map[int64]struct{})
}

// touchLocked 把 id 移到访问序尾部（调用方需持有 mu）。
func (c *imageCache) touchLocked(id int64) {
	for i, v := range c.order {
		if v == id {
			c.order = append(c.order[:i], c.order[i+1:]...)
			c.order = append(c.order, id)
			return
		}
	}
}
