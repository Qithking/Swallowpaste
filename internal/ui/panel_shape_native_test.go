// 原生目标下的面板首开形状取证：复现用户主诉「首开时主界面外有比卡片大一圈的直角包裹，重开正常」。
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

func TestMain(m *testing.M) {
	if nsgotest.Target() == "" {
		os.Exit(m.Run()) // headless 维持默认生命周期，不影响既有全量测试
	}
	nsgotest.MainFunc(m.Run) // 原生目标须让渡主线程给平台 runloop
}

func TestNativePanelFitsContent(t *testing.T) {
	if nsgotest.Target() == "" {
		t.Skip("需要原生目标：nsgo test -target macos")
	}
	var pp *PopupPanel
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		store := history.OpenStoreAt(filepath.Join(t.TempDir(), "h.db"), 20)
		t.Cleanup(func() { store.Close() })
		// 注入等量历史，贴近生产首开内容高度
		for i := range 14 {
			_, _ = store.Record(&history.Item{Kind: history.KindText, Text: fmt.Sprintf("取证条目 %d — 一段足够长的剪贴板文本用于撑高列表行", i)})
		}
		s := settings.Load()
		s.MaxItems = 20
		s.PopupHeight = 697 // 钉死高度不依赖用户真实配置，保证用例可复现
		pp = NewPopupPanel(cx, store, s)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	// 首开：与生产托盘/热键路径等价的 Show
	app.Post(func() { pp.Window.Show() })
	app.Advance(300 * time.Millisecond)
	app.Settle()

	surfaces := app.Surfaces()
	if len(surfaces) < 1 {
		t.Fatalf("无 surface")
	}
	ws := surfaces[0].WindowState()
	optW := float64(pp.state.s.PopupWidth) + previewWidthPt + 2*panelShadowPad
	// fitSlackPt：FitContent 收缩后允许窗口宽与上限的容差；短内容应远小于上限，贴边即未收缩
	const fitSlackPt = 20
	t.Logf("首开窗框 w=%v h=%v 选项上限宽=%v 高=%v", ws.Frame.Width, ws.Frame.Height, optW, float64(panelMaxH+2*panelShadowPad))
	if float64(ws.Frame.Width) >= optW-fitSlackPt {
		t.Fatalf("首开窗口宽贴上限（%v≈%v）：FitContent 未按内容收缩", ws.Frame.Width, optW)
	}
	// 原生窗口上的补设必须真实生效（contentView/themeFrame 圆角裁剪），否则首开内容越界直角回归。
	if pp.state.nativeWindow != 0 && !applyPanelWindowShape(pp.state.nativeWindow) {
		t.Errorf("applyPanelWindowShape 在原生窗口上未生效（contentView 圆角补设失败）")
	}
}
