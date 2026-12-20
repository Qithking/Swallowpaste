// Package lru 的泛型 LRU 缓存全功能测试：命中刷新访问序、超限淘汰最旧、更新已存在键、
// Reset 清空、零上限语义，以及并发读写在 -race 下无数据竞争。
package lru

import (
	"fmt"
	"sync"
	"testing"
)

func TestNewAndGetMiss(t *testing.T) {
	c := New[string, int](3)
	if _, ok := c.Get("missing"); ok {
		t.Fatal("未命中的键应返回 false")
	}
	if c.Len() != 0 {
		t.Fatalf("新缓存应为空，got %d", c.Len())
	}
}

func TestPutGetRefreshOrder(t *testing.T) {
	c := New[string, int](2)
	c.Put("a", 1)
	c.Put("b", 2)

	// 访问 a 刷新其访问序，使 b 成为最旧
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatalf("Get(a) = (%d, %v), want (1, true)", v, ok)
	}

	// 插入 c 应淘汰最旧的 b
	c.Put("c", 3)
	if _, ok := c.Get("b"); ok {
		t.Fatal("b 应被淘汰（最久未访问）")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a 刚被访问不应被淘汰")
	}
	if _, ok := c.Get("c"); !ok {
		t.Fatal("c 应存在")
	}
	if c.Len() != 2 {
		t.Fatalf("容量 2 时 Len = %d", c.Len())
	}
}

func TestPutUpdateExistingKeepsOrder(t *testing.T) {
	c := New[int, string](2)
	c.Put(1, "old")
	c.Put(2, "keep")
	// 更新 1 的值应把它移到最近访问端，避免被立即淘汰
	c.Put(1, "new")
	c.Put(3, "evict")

	if v, ok := c.Get(1); !ok || v != "new" {
		t.Fatalf("更新后 Get(1) = (%q, %v), want (\"new\", true)", v, ok)
	}
	if _, ok := c.Get(2); ok {
		t.Fatal("2 是最旧条目，应被淘汰")
	}
	if _, ok := c.Get(3); !ok {
		t.Fatal("3 应存在")
	}
}

func TestEvictionOrderIsLRU(t *testing.T) {
	c := New[int, int](3)
	for i := 1; i <= 3; i++ {
		c.Put(i, i*10)
	}
	// 依次访问 1、2，使 3 成为最旧
	c.Get(1)
	c.Get(2)
	c.Put(4, 40)

	if _, ok := c.Get(3); ok {
		t.Fatal("3 应被淘汰")
	}
	for _, k := range []int{1, 2, 4} {
		if _, ok := c.Get(k); !ok {
			t.Errorf("%d 应保留", k)
		}
	}
}

func TestLenTracksEntries(t *testing.T) {
	c := New[int, int](5)
	for i := 0; i < 5; i++ {
		c.Put(i, i)
	}
	if c.Len() != 5 {
		t.Fatalf("Len = %d, want 5", c.Len())
	}
	// 重复 Put 同一键不增加条目数
	c.Put(0, 99)
	if c.Len() != 5 {
		t.Fatalf("重复写入后 Len = %d, want 5", c.Len())
	}
}

func TestResetClearsAll(t *testing.T) {
	c := New[int, int](3)
	c.Put(1, 1)
	c.Put(2, 2)
	c.Reset()
	if c.Len() != 0 {
		t.Fatalf("Reset 后 Len = %d, want 0", c.Len())
	}
	if _, ok := c.Get(1); ok {
		t.Fatal("Reset 后不应命中任何键")
	}
	// Reset 后可继续使用
	c.Put(3, 3)
	if v, ok := c.Get(3); !ok || v != 3 {
		t.Fatal("Reset 后应可正常写入读取")
	}
}

// TestZeroAndNegativeMax 验证 max<=0 的边界语义：每次 Put 后循环淘汰把缓存清空（不 panic、不留条目）。
func TestZeroAndNegativeMax(t *testing.T) {
	for _, max := range []int{0, -1, -100} {
		c := New[int, int](max)
		c.Put(1, 1)
		if c.Len() != 0 {
			t.Fatalf("max=%d 时 Put 后 Len = %d, want 0", max, c.Len())
		}
		if _, ok := c.Get(1); ok {
			t.Fatalf("max=%d 时不应有条目留存", max)
		}
	}
}

// TestGenericTypes 验证不同键值类型的实例化与行为一致。
func TestGenericTypes(t *testing.T) {
	c := New[int, string](2)
	c.Put(1, "one")
	c.Put(2, "two")
	if v, ok := c.Get(1); !ok || v != "one" {
		t.Fatalf("Get(1) = (%q, %v)", v, ok)
	}

	type key struct{ a, b int }
	kc := New[key, bool](1)
	kc.Put(key{1, 2}, true)
	if v, ok := kc.Get(key{1, 2}); !ok || !v {
		t.Fatalf("结构体键 Get = (%v, %v)", v, ok)
	}
}

// TestConcurrentAccess 并发读写 + -race：验证互斥锁覆盖所有路径。
func TestConcurrentAccess(t *testing.T) {
	c := New[int, int](64)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				k := (g*200 + i) % 100
				switch i % 3 {
				case 0:
					c.Put(k, i)
				case 1:
					c.Get(k)
				default:
					c.Len()
				}
			}
		}(g)
	}
	wg.Wait()
	if c.Len() > 64 {
		t.Fatalf("Len 超过上限: %d", c.Len())
	}
}

// TestManyKeys 随机序列的淘汰不变量：任意时刻条目数不超过 max，且最近写入的键一定可读。
func TestManyKeys(t *testing.T) {
	const max = 4
	c := New[string, int](max)
	for i := 0; i < 100; i++ {
		k := fmt.Sprintf("k%d", i)
		c.Put(k, i)
		if c.Len() > max {
			t.Fatalf("i=%d 时 Len=%d 超过 max=%d", i, c.Len(), max)
		}
	}
	last := "k99"
	if v, ok := c.Get(last); !ok || v != 99 {
		t.Fatalf("最近写入的键必须可读，got (%d, %v)", v, ok)
	}
}
