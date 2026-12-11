package ui

// 第十二轮内存优化 TDD：imageCache 为图片二进制的 LRU 缓存。
// 列表条目只存 ImageW/ImageH 元数据，图片按需经 store.GetImage 加载后
// 缓存，避免最多 200 张图片二进制全部常驻 items signal。

import (
	"sync"
	"testing"
)

// TestImageCacheLRU 验证：未命中查询、命中不重查、访问刷新淘汰顺序、
// 超上限淘汰最久未用、失败标记防重复查询、并发安全。
func TestImageCacheLRU(t *testing.T) {
	c := newImageCache(2)

	// 空缓存未命中
	if _, ok := c.get(1); ok {
		t.Fatal("空缓存应未命中")
	}

	c.put(1, []byte("a"))
	c.put(2, []byte("b"))

	// 命中且返回缓存数据（不再查 store）
	if v, ok := c.get(1); !ok || string(v) != "a" {
		t.Fatalf("get(1) = (%q, %v), want (a, true)", v, ok)
	}

	// 刚访问 1，再放入 3 → 淘汰最久未用的 2
	c.put(3, []byte("c"))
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
	c.put(3, []byte("c2"))
	if v, ok := c.get(3); !ok || string(v) != "c2" {
		t.Fatalf("覆盖写入 get(3) = (%q, %v), want (c2, true)", v, ok)
	}
	if _, ok := c.get(1); !ok {
		t.Error("覆盖写入不应挤出其他条目")
	}

	// 失败标记：防止加载失败条目反复查询；成功写入后清除
	c.markFailed(9)
	if !c.hasFailed(9) {
		t.Error("markFailed 后 hasFailed(9) 应为 true")
	}
	c.put(9, []byte("x"))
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
			c.put(n, []byte("d"))
			c.get(n)
			c.markFailed(n + 100)
			c.hasFailed(n + 100)
		}(int64(i))
	}
	wg.Wait()

	// 上限仍生效：16 个 put 后不超过 max
	if size := c.size(); size > 8 {
		t.Errorf("缓存 size = %d, want <= 8", size)
	}
}

// TestImageCacheClear 验证（第十六轮内存优化）：面板隐藏时清空缓存——
// 条目、访问序与失败标记全部清空，之后 get 未命中、可重新加载。
func TestImageCacheClear(t *testing.T) {
	c := newImageCache(4)
	c.put(1, []byte("a"))
	c.put(2, []byte("b"))
	c.markFailed(3)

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
	c.put(4, []byte("d"))
	if data, ok := c.get(4); !ok || string(data) != "d" {
		t.Errorf("Clear 后重新 put/get = (%q, %v), want (d, true)", data, ok)
	}
}
