package ui

// 图片二进制 LRU 缓存：条目只存元数据，图片渲染时按需经 store.GetImage 加载并缓存于此，超上限淘汰最久未访问。

import (
	"sync"
	"time"

	"github.com/thking/swallowpaste/internal/lru"
)

// imageCache 线程安全的图片二进制 LRU 缓存（内部复用 lru.Cache）；failed 防止加载失败条目重复查询。
// gen 代数：Clear 时递增，后台加载完成的写入凭代数校验，清空后完成的旧加载不再入缓存（r100 H1 幽灵驻留）。
// inflight 进行中加载登记（r100 M2）：同一图片并发加载去重，等待者复用 leader 的结果。
type imageCache struct {
	mu       sync.Mutex
	cache    *lru.Cache[int64, []byte]
	failed   map[int64]struct{}
	gen      int
	inflight map[int64]chan struct{}
}

// newImageCache 创建上限为 max 的缓存。
func newImageCache(max int) *imageCache {
	return &imageCache{
		cache:    lru.New[int64, []byte](max),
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
	return c.cache.Get(id)
}

// put 写入缓存并清除失败标记；gen 不为当前代数时丢弃（面板已隐藏清空，避免后台完成的加载重新驻留，r100 H1）。
func (c *imageCache) put(gen int, id int64, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	c.cache.Put(id, data)
	delete(c.failed, id)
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
	return c.cache.Len()
}

// Clear 清空全部条目与失败标记并递增代数（面板隐藏时调用，图片不再驻留内存，下次显示按需重载）。
// 同时关闭所有 inflight channel：残留等待者 goroutine 被唤醒后不会永久阻塞（D8）。
func (c *imageCache) Clear() {
	c.mu.Lock()
	c.cache.Reset()
	c.failed = make(map[int64]struct{})
	// 关闭所有 inflight channel：leader 异常退出或 Clear 在 leader goroutine 中途触发时，
	// 等待者不能永远卡在 <-done
	for id, ch := range c.inflight {
		close(ch)
		delete(c.inflight, id)
	}
	c.gen++
	c.mu.Unlock()
}

// waitFor 阻塞等指定 id 的 inflight load 完成或超时；超时返回 false，调用方可选择放弃等待。
// 不改 inflight map，仅给等待者侧加兜底（D8）。
func (c *imageCache) waitFor(id int64, timeout time.Duration) bool {
	c.mu.Lock()
	ch, ok := c.inflight[id]
	c.mu.Unlock()
	if !ok {
		return true // 无 inflight：leader 已完成或不存在
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return false
	}
}
