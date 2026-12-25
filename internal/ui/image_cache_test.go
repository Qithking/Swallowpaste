package ui

// imageCache TDD：图片二进制 LRU 缓存——列表条目只存 ImageW/ImageH 元数据，图片按需经 store.GetImage 加载后缓存，避免大量图片二进制常驻 items signal。

import (
	"sync"
	"testing"
)

// TestImageCacheLRU 验证：未命中查询、命中不重查、访问刷新淘汰顺序、超上限淘汰最久未用、失败标记防重复查询、并发安全。
func TestImageCacheLRU(t *testing.T) {
	c := newImageCache(2)

	// 空缓存未命中
	if _, ok := c.get(1); ok {
		t.Fatal("空缓存应未命中")
	}

	c.put(c.generation(), 1, []byte("a"))
	c.put(c.generation(), 2, []byte("b"))

	// 命中且返回缓存数据（不再查 store）
	if v, ok := c.get(1); !ok || string(v) != "a" {
		t.Fatalf("get(1) = (%q, %v), want (a, true)", v, ok)
	}

	// 刚访问 1，再放入 3 → 淘汰最久未用的 2
	c.put(c.generation(), 3, []byte("c"))
	if _, ok := c.get(2); ok {
		t.Error("get(2) 应被淘汰（最久未用）")
	}
	if _, ok := c.get(1); !ok {
		t.Error("get(1) 应保留（刚访问过）")
	}
	if v, ok := c.get(3); !ok || string(v) != "c" {
		t.Fatalf("get(3) = (%q, %v), want (c, true)", v, ok)
	}

	// 同 id 覆盖写入不扩容
	c.put(c.generation(), 3, []byte("c2"))
	if v, ok := c.get(3); !ok || string(v) != "c2" {
		t.Fatalf("覆盖写入 get(3) = (%q, %v), want (c2, true)", v, ok)
	}
	if _, ok := c.get(1); !ok {
		t.Error("覆盖写入不应挤出其他条目")
	}

	// 失败标记：防止加载失败条目反复查询；成功写入后清除
	c.markFailed(c.generation(), 9)
	if !c.hasFailed(9) {
		t.Error("markFailed 后 hasFailed(9) 应为 true")
	}
	c.put(c.generation(), 9, []byte("x"))
	if c.hasFailed(9) {
		t.Error("成功写入后失败标记应清除")
	}
}

// TestImageCacheConcurrent 验证并发读写安全（异步加载回调与渲染并发）。
func TestImageCacheConcurrent(t *testing.T) {
	c := newImageCache(8)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(n int64) {
			defer wg.Done()
			c.put(c.generation(), n, []byte("d"))
			c.get(n)
			c.markFailed(c.generation(), n+100)
			c.hasFailed(n + 100)
		}(int64(i))
	}
	wg.Wait()

	// 上限仍生效：16 个 put 后不超过 max
	if size := c.size(); size > 8 {
		t.Errorf("缓存 size = %d, want <= 8", size)
	}
}

// TestImageCacheClear 验证面板隐藏时清空缓存：条目、访问序与失败标记全部清空，之后 get 未命中、可重新写入。
func TestImageCacheClear(t *testing.T) {
	c := newImageCache(4)
	c.put(c.generation(), 1, []byte("a"))
	c.put(c.generation(), 2, []byte("b"))
	c.markFailed(c.generation(), 3)

	c.Clear()

	if got := c.size(); got != 0 {
		t.Errorf("Clear 后 size = %d, want 0", got)
	}
	if _, ok := c.get(1); ok {
		t.Error("Clear 后 get(1) 应未命中")
	}
	if _, ok := c.get(2); ok {
		t.Error("Clear 后 get(2) 应未命中")
	}
	if c.hasFailed(3) {
		t.Error("Clear 后失败标记应清空")
	}
	// 清空后可重新写入
	c.put(c.generation(), 4, []byte("d"))
	if data, ok := c.get(4); !ok || string(data) != "d" {
		t.Errorf("Clear 后重新 put/get = (%q, %v), want (d, true)", data, ok)
	}
}

// TestImageCacheGeneration r100 H1：Clear 递增代数后，旧代数的后台写入（put/markFailed）被丢弃，
// 防止面板隐藏清空后预载完成的图片重新驻留内存。
func TestImageCacheGeneration(t *testing.T) {
	c := newImageCache(4)
	staleGen := c.generation()
	c.put(staleGen, 1, []byte("a"))

	// 面板隐藏清空：代数递增
	c.Clear()
	if c.generation() != staleGen+1 {
		t.Fatalf("Clear 后代数应为 %d, got %d", staleGen+1, c.generation())
	}

	// 旧代数写入被丢弃（预载/懒加载在清空后完成）
	c.put(staleGen, 2, []byte("stale"))
	c.markFailed(staleGen, 3)
	if got := c.size(); got != 0 {
		t.Errorf("旧代数 put 不应入缓存, size = %d", got)
	}
	if c.hasFailed(3) {
		t.Error("旧代数 markFailed 不应生效")
	}

	// 当前代数写入正常
	c.put(c.generation(), 2, []byte("fresh"))
	if data, ok := c.get(2); !ok || string(data) != "fresh" {
		t.Fatalf("当前代数 put/get = (%q, %v), want (fresh, true)", data, ok)
	}
}

// TestImageCacheInflightDedup r100 M2：同一图片并发加载去重——首个 beginLoad 为 leader，后续等待者
// 拿到同一 channel；endLoad 写入缓存/失败标记后唤醒等待者并移除登记。
func TestImageCacheInflightDedup(t *testing.T) {
	c := newImageCache(4)

	// 首个登记为 leader
	ch1, leader := c.beginLoad(1)
	if !leader || ch1 == nil {
		t.Fatal("首个 beginLoad 应为 leader 且返回 channel")
	}
	// 等待者复用同一 channel，不再重复登记
	ch2, leader2 := c.beginLoad(1)
	if leader2 {
		t.Error("同 id 第二次 beginLoad 应为等待者")
	}
	if ch2 != ch1 {
		t.Error("等待者应拿到与 leader 相同的 channel")
	}

	// leader 完成成功路径：等待者被唤醒、数据入缓存、登记移除
	c.endLoad(c.generation(), 1, true, []byte("img"))
	select {
	case <-ch1:
	default:
		t.Error("endLoad 成功后等待者 channel 应已关闭")
	}
	if data, ok := c.get(1); !ok || string(data) != "img" {
		t.Errorf("endLoad 成功后 get(1) = (%q, %v), want (img, true)", data, ok)
	}
	ch, isLeader := c.beginLoad(1)
	if !isLeader {
		t.Error("endLoad 移除登记后重新 beginLoad 应为 leader")
	}
	c.endLoad(c.generation(), 1, false, nil) // 清理本次登记
	<-ch

	// 失败路径：等待者被唤醒、条目标记失败且不入缓存
	ch3, leader3 := c.beginLoad(2)
	if !leader3 {
		t.Fatal("beginLoad(2) 应为 leader")
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-ch3 // 阻塞等待 endLoad 唤醒（未唤醒则测试超时失败）
	}()
	c.endLoad(c.generation(), 2, false, nil)
	wg.Wait()
	if !c.hasFailed(2) {
		t.Error("endLoad 失败路径应 markFailed")
	}
	if _, ok := c.get(2); ok {
		t.Error("失败加载不应入缓存")
	}
}

// TestImageCacheByteBudget 验证字节预算兜底：条数上限很大时仍受字节预算约束，从最久未用淘汰，且记账与真实驻留一致（不出现条数淘汰导致的虚高）。
func TestImageCacheByteBudget(t *testing.T) {
	c := newImageCache(1000) // 只靠条数不会触发淘汰，验证字节预算独立生效
	entry := int(imageCacheByteBudget / 16)
	n := 20 // 20 × 1/16 预算 = 1.25 倍预算，须挤掉最旧的若干条
	for i := 0; i < n; i++ {
		c.put(c.generation(), int64(i), make([]byte, entry))
	}
	if got := c.cache.Bytes(); got > imageCacheByteBudget {
		t.Errorf("Bytes = %d, want <= %d", got, imageCacheByteBudget)
	}
	if _, ok := c.get(int64(n - 1)); !ok {
		t.Error("最近写入的条目应保留")
	}
	if _, ok := c.get(0); ok {
		t.Error("超出字节预算的最旧条目应被淘汰")
	}

	// 记账一致性：混长度条目下 Bytes 必须精确等于真实驻留字节（条数淘汰若只减条数不减字节即虚高）
	mixed := newImageCache(2)
	sizes := []int{64, 128, 256}
	for i, s := range sizes {
		mixed.put(mixed.generation(), int64(i), make([]byte, s))
	}
	if want := int64(sizes[1] + sizes[2]); mixed.cache.Bytes() != want {
		t.Errorf("Bytes = %d, want %d（键 0 已按条数淘汰，记账须同步回落）", mixed.cache.Bytes(), want)
	}
	if mixed.size() != 2 {
		t.Errorf("条目数 = %d, want 2", mixed.size())
	}

	// 小图场景：条数上限先触发时字节记账须同步回落，缓存不被排空
	small := newImageCache(3)
	for i := 0; i < 8; i++ {
		small.put(small.generation(), int64(i), make([]byte, 1024))
	}
	if small.size() != 3 {
		t.Errorf("小图场景条目数 = %d, want 3（不应被字节预算排空）", small.size())
	}
	if got := small.cache.Bytes(); got != 3*1024 {
		t.Errorf("小图场景 Bytes = %d, want %d", got, 3*1024)
	}

	// 淘汰后字节数随 Clear 归零
	c.Clear()
	if got := c.cache.Bytes(); got != 0 {
		t.Errorf("Clear 后 Bytes = %d, want 0", got)
	}
}
