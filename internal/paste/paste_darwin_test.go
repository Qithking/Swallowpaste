//go:build darwin

package paste

import (
	"testing"
	"time"
)

// TestAvailableAXProbe P3-4.5：Available 走 AXIsProcessTrustedWithOptions 进程内探测（零子进程），
// 20 次调用须远快于原 osascript 子进程模式（fork+进程启动 ≥30ms/次），且未授权时也不弹窗（prompt=false）。
func TestAvailableAXProbe(t *testing.T) {
	start := time.Now()
	for i := 0; i < 20; i++ {
		_ = Available()
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("AX 进程内探测 20 次耗时 %v，疑似仍走子进程", d)
	}
}
