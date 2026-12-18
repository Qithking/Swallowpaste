//go:build linux

// Linux 事件驱动剪贴板监听（文档第 12 项）：Wayland 走 data-control（golang.design/x/clipboard）、
// X11 走 XFixes v5（go-xgb），均纯 Go 只收信号，读取入库走 nsgo；失败由 StartPoller 回退纯轮询。
package clipboard

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/probakowski/go-xgb"
	"github.com/probakowski/go-xgb/xfixes"
	"github.com/probakowski/go-xgb/xproto"
	"golang.design/x/clipboard"
)

// backendKind 标识 Linux 监听后端。
type backendKind int

const (
	backendWayland backendKind = iota
	backendX11
)

// linuxWatcher 是 Linux 平台的剪贴板变化监听器，事件独占（启动成功后轮询停止）。
// debounceCh 防抖：50ms 内多次通知只触发一次 onChange，避免多格式复制产生多次完整剪贴板读取。
type linuxWatcher struct {
	backend    backendKind
	cancel     context.CancelFunc
	mu         sync.Mutex
	xconn      *xgb.XConn
	atom       xproto.Atom
	onChange   func()
	stopOnce   sync.Once
	debounceCh chan struct{} // 收到通知后写入此 channel，由 debounceLoop 合并
}

// newPlatformWatcher 按会话环境选择后端：Wayland 会话优先，其次 X11；无显示环境回退轮询。
func newPlatformWatcher() clipboardWatcher {
	if os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland" {
		return &linuxWatcher{backend: backendWayland}
	}
	if os.Getenv("DISPLAY") != "" {
		return &linuxWatcher{backend: backendX11}
	}
	return nil
}

// Start 同步初始化所选后端；失败返回 error，调用方回退纯轮询。
func (w *linuxWatcher) Start(cx *core.Scope, onChange func()) error {
	w.mu.Lock()
	w.onChange = onChange
	w.debounceCh = make(chan struct{}, 1)
	w.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	var err error
	switch w.backend {
	case backendWayland:
		err = w.startWayland(ctx)
	case backendX11:
		err = w.startX11()
	default:
		err = fmt.Errorf("clipboard: unknown linux backend %d", w.backend)
	}
	if err != nil {
		cancel()
		return err
	}
	w.mu.Lock()
	w.cancel = cancel
	w.mu.Unlock()
	// 启动防抖循环
	go w.debounceLoop(ctx)
	return nil
}

// startWayland 用 golang.design/x/clipboard 的 Wayland data-control 监听全部格式变化。
func (w *linuxWatcher) startWayland(ctx context.Context) error {
	if err := clipboard.Init(); err != nil {
		return err
	}
	ch := clipboard.Watch(ctx)
	go w.watchChannel(ctx, ch)
	return nil
}

// debounceFire 把通知写入防抖 channel；debounceLoop 会在 50ms 静默后触发一次 onChange。
// 非阻塞写入：channel 缓冲为 1，已有待处理通知时直接丢弃（合并）。
func (w *linuxWatcher) debounceFire() {
	select {
	case w.debounceCh <- struct{}{}:
	default:
	}
}

// debounceLoop 从 debounceCh 读取通知，50ms 内无新通知则触发 onChange。
// 这样一次多格式复制产生的多次通知只触发一次完整剪贴板读取。
func (w *linuxWatcher) debounceLoop(ctx context.Context) {
	const debounceDelay = 50 * time.Millisecond
	for {
		select {
		case <-w.debounceCh:
			// 收到通知后等待 50ms，期间的新通知会被合并（channel 积压后非阻塞写入丢弃）
			select {
			case <-time.After(debounceDelay):
				fireOnChange(&w.mu, &w.onChange)
			case <-ctx.Done():
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// watchChannel 转发 Watch 通道变化到防抖 channel；ctx 取消或通道关闭后退出。
// 一次多格式复制可能触发多次通知，由防抖循环合并为一次 onChange。
func (w *linuxWatcher) watchChannel(ctx context.Context, ch <-chan clipboard.Data) {
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
			w.debounceFire()
		case <-ctx.Done():
			return
		}
	}
}

// startX11 建独立 X 连接，注册 XFixes v5 的 CLIPBOARD selection 变化监听。
func (w *linuxWatcher) startX11() error {
	conn, buf, err := xgb.Dial("")
	if err != nil {
		return err
	}
	if err := xfixes.Register(conn); err != nil {
		return failConn(conn, err)
	}
	setup, err := xproto.Setup(conn, buf)
	if err != nil {
		return failConn(conn, err)
	}
	reply, err := xfixes.QueryVersion(conn, 5, 0)
	if err != nil || reply.MajorVersion < 5 {
		return failConn(conn, fmt.Errorf("clipboard: XFixes v5+ unsupported (major=%d)", reply.MajorVersion))
	}
	// CLIPBOARD 不在核心协议预定义 atom 列表，需 InternAtom 获取
	atomReply, err := xproto.InternAtom(conn, false, uint16(len("CLIPBOARD")), "CLIPBOARD")
	if err != nil {
		return failConn(conn, err)
	}
	// 任一 screen 的 root 均可收到 selection 变化（selection 是 server 级），取首个
	screen := setup.Roots[0]
	win := xproto.Window(conn.NewXID())
	if err := xproto.CreateWindow(conn, screen.RootDepth, win, screen.Root,
		0, 0, 1, 1, 0, xproto.WindowClassInputOnly, screen.RootVisual,
		0, nil); err != nil {
		return failConn(conn, err)
	}
	if err := xfixes.SelectSelectionInput(conn, win, atomReply.Atom,
		xfixes.SelectionEventMaskSetSelectionOwner); err != nil {
		return failConn(conn, err)
	}
	w.mu.Lock()
	w.xconn = conn
	w.atom = atomReply.Atom
	w.mu.Unlock()
	go w.x11Loop()
	return nil
}

// failConn 关闭连接并返回原错误（startX11 各失败出口共用）。
func failConn(conn *xgb.XConn, err error) error {
	conn.Close()
	return err
}

// x11Loop 等待事件并转发 CLIPBOARD 变化；连接被 Stop 关闭后 Recv 返回错误退出。
func (w *linuxWatcher) x11Loop() {
	w.mu.Lock()
	conn := w.xconn
	atom := w.atom
	w.mu.Unlock()
	for {
		ev, err := conn.Recv()
		if err != nil || ev == nil {
			return
		}
		if se, ok := ev.(*xfixes.SelectionNotifyEvent); ok && se.Selection == atom {
			w.debounceFire()
		}
	}
}

// Stop 停止监听：清空 onChange 防止防抖循环触发已失效的回调；Wayland 取消 context（Watch 通道关闭退出），X11 关闭连接（Recv 报错退出）。
func (w *linuxWatcher) Stop() {
	w.stopOnce.Do(func() {
		w.mu.Lock()
		w.onChange = nil // 清空回调：防抖循环可能仍在等待 50ms 定时器，置 nil 使 fireOnChange 跳过
		cancel := w.cancel
		conn := w.xconn
		w.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if conn != nil {
			conn.Close()
		}
	})
}
