package ui

// 图片二进制 LRU 缓存：条目只存元数据，图片渲染时按需经 store.GetImage 加载并缓存于此，超上限淘汰最久未访问。

import "sync"

// imageCacheMax 条目数上限：全量缓存历史图片，打开面板时预加载后滚动全程命中不再空白。
const imageCacheMax = 64

// imageCache 线程安全的图片二进制 LRU 缓存：order 维护访问序（尾部最近）；failed 防止加载失败条目重复查询。
// gen 代数：Clear 时递增，后台加载完成的写入凭代数校验，清空后完成的旧加载不再入缓存（r100 H1 幽灵驻留）。
// inflight 进行中加载登记（r100 M2）：同一图片并发加载去重，等待者复用 leader 的结果。
type imageCache struct {
	mu       sync.Mutex
	max      int
	entries  map[int64][]byte
	order    []int64
	failed   map[int64]struct{}
	gen      int
	inflight map[int64]chan struct{}
}

// newImageCache 创建上限为 max 的缓存。
func newImageCache(max int) *imageCache {
	return &imageCache{
		max:      max,
		entries:  make(map[int64][]byte),
		failed:   make(map[int64]struct{}),
		inflight: make(map[int64]chan struct{}),
	}
}

// beginLoad 登记进行中加载：首个调用者为 leader（负责发起 GetImage），后续等待者拿到同一 channel
// 待 endLoad 唤醒后读缓存补画（r100 M2 并发去重）。
func (c *imageCache) beginLoad(id int64) (done chan struct{}, leader bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch, ok := c.inflight[id]; ok {
		return ch, false
	}
	ch := make(chan struct{})
	c.inflight[id] = ch
	return ch, true
}

// endLoad 收口加载结果：凭代数写缓存或标失败（put/markFailed 内含校验），唤醒等待者并移除登记。
func (c *imageCache) endLoad(gen int, id int64, ok bool, data []byte) {
	c.mu.Lock()
	ch := c.inflight[id]
	delete(c.inflight, id)
	c.mu.Unlock()
	if ok {
		c.put(gen, id, data)
	} else {
		c.markFailed(gen, id)
	}
	if ch != nil {
		close(ch)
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

// put 写入缓存并清除失败标记；gen 不为当前代数时丢弃（面板已隐藏清空，避免后台完成的加载重新驻留，r100 H1）；超上限时淘汰最久未访问的条目。
func (c *imageCache) put(gen int, id int64, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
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

// markFailed 记录加载失败的条目（防止重复查询）；gen 不为当前代数时丢弃（与 put 同理）。
func (c *imageCache) markFailed(gen int, id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	c.failed[id] = struct{}{}
}

// generation 返回当前代数（异步加载发起前捕获，完成写入时凭此校验）。
func (c *imageCache) generation() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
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

// Clear 清空全部条目与失败标记并递增代数（面板隐藏时调用，图片不再驻留内存，下次显示按需重载）。
func (c *imageCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[int64][]byte)
	c.order = c.order[:0]
	c.failed = make(map[int64]struct{})
	c.gen++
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
