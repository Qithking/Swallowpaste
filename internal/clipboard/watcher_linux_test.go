//go:build linux

package clipboard

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"golang.design/x/clipboard"
)

// waitFor 轮询等待条件成立，超时失败（CI 慢机器下比固定 sleep 稳）。
func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}

func TestNewPlatformWatcherBackendSelection(t *testing.T) {
	cases := []struct {
		name        string
		waylandDisp string
		sessionType string
		display     string
		wantBackend backendKind
		wantNil     bool
	}{
		{"Wayland 显示变量优先", "wayland-0", "x11", ":0", backendWayland, false},
		{"会话类型 Wayland", "", "wayland", ":0", backendWayland, false},
		{"X11 回退", "", "x11", ":0", backendX11, false},
		{"无显示环境返回 nil", "", "", "", 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("WAYLAND_DISPLAY", c.waylandDisp)
			t.Setenv("XDG_SESSION_TYPE", c.sessionType)
			t.Setenv("DISPLAY", c.display)
			w := newPlatformWatcher()
			if c.wantNil {
				if w != nil {
					t.Fatalf("无显示环境应返回 nil")
				}
				return
			}
			lw, ok := w.(*linuxWatcher)
			if !ok || lw.backend != c.wantBackend {
				t.Fatalf("后端选择错误: got %v", lw)
			}
		})
	}
}

func TestDebounceLoopMergesNotifications(t *testing.T) {
	var count int32
	w := &linuxWatcher{
		onChange:   func() { atomic.AddInt32(&count, 1) },
		debounceCh: make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.debounceLoop(ctx)

	// 50ms 窗口内连发三次，应合并为一次回调
	w.debounceFire()
	w.debounceFire()
	w.debounceFire()
	waitFor(t, 2*time.Second, func() bool { return atomic.LoadInt32(&count) == 1 })
	time.Sleep(80 * time.Millisecond)
	if atomic.LoadInt32(&count) != 1 {
		t.Fatalf("三次连发应合并为一次, got %d", atomic.LoadInt32(&count))
	}

	// 静默后再发一次，应触发第二次回调
	w.debounceFire()
	waitFor(t, 2*time.Second, func() bool { return atomic.LoadInt32(&count) == 2 })

	// ctx 取消后循环退出，不再触发
	cancel()
	time.Sleep(120 * time.Millisecond)
	w.debounceFire()
	time.Sleep(80 * time.Millisecond)
	if atomic.LoadInt32(&count) != 2 {
		t.Fatalf("取消后不应再触发回调, got %d", atomic.LoadInt32(&count))
	}
}

func TestWatchChannelForwardAndExit(t *testing.T) {
	w := &linuxWatcher{debounceCh: make(chan struct{}, 1)}
	ch := make(chan clipboard.Data, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		w.watchChannel(ctx, ch)
		close(done)
	}()

	// 通道通知应转发到防抖 channel
	ch <- clipboard.Data{}
	select {
	case <-w.debounceCh:
	case <-time.After(2 * time.Second):
		t.Fatal("通知未转发到防抖 channel")
	}

	// 通道关闭后 watchChannel 退出
	close(ch)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("通道关闭后未退出")
	}
}

func TestStopClearsCallbackAndIsIdempotent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var count int32
	w := &linuxWatcher{
		onChange:   func() { atomic.AddInt32(&count, 1) },
		cancel:     cancel,
		debounceCh: make(chan struct{}, 1),
	}
	loopDone := make(chan struct{})
	go func() {
		w.debounceLoop(ctx)
		close(loopDone)
	}()

	w.Stop()
	w.mu.Lock()
	gone := w.onChange == nil
	w.mu.Unlock()
	if !gone {
		t.Fatal("Stop 后回调应被清空")
	}
	// cancel 生效：防抖循环退出
	select {
	case <-loopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop 后防抖循环未退出")
	}
	// stopOnce 幂等：二次调用不 panic
	w.Stop()
}
