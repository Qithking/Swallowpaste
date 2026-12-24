package ui

// 主题设置生效回归测试：验证 reloadSettings 后应用级外观（cx.Dark()）跟随主题设置变化。
// 根因：reloadSettings 只更新了 p.dark 变量（自定义配色用），未调用 cx.SetAppearance()
// 设置应用级外观，导致原生 UI 控件（Switch/Select/Input/标题栏等）不跟随主题变化。

import (
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// TestThemeChangeUpdatesAppAppearance 验证：设置 Theme=dark 并保存到磁盘后调用 reloadSettings，
// cx.Dark() 应返回 true（应用级外观跟随主题设置）。
//
// 修复前：reloadSettings 只更新 p.dark 变量，不调用 cx.SetAppearance()，
// cx.Dark() 始终跟随系统外观而非主题设置，导致原生控件外观不变。
func TestThemeChangeUpdatesAppAppearance(t *testing.T) {
	// 隔离配置目录，避免写入真实用户配置（跨平台兼容）
	isolateUserConfigDir(t)

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := settings.Default() // Theme=system
		st = &PopupState{
			cx:            cx,
			selector:      base.NewSelection(cx, false),
			s:             s,
			settingsSig:   core.NewSignal(cx, 1),
			prefsSig:      core.NewSignal(cx, 1), // P7-8.1
			appearanceSig: core.NewSignal(cx, 1), // P7-8.1
			panelH:        core.NewSignal(cx, clampPanelH(s.PopupHeight)),
			panelSig:      core.NewSignal[*core.Window](cx, nil), // watchShown 跟踪读：未接面板时保持 nil 死链
			panelNowH:     core.NewSignal[float64](cx, 0),
			items:         core.NewSignalFunc(cx, []history.Item{}, nil),
			search:        core.NewSignal(cx, ""),
			hint:          core.NewSignal(cx, ""),
			preview:       core.NewSignal(cx, false),
			alignRight:    core.NewSignal(cx, false),
			menuRow:       core.NewSignal(cx, int64(-1)), // 右键菜单高亮信号：reloadSettings→refresh 复位需要
			iconReady:     core.NewSignal(cx, false),
			iconBump:      core.NewSignal(cx, 0),
			image:         popupImageState{bump: core.NewSignal(cx, 0), cache: newImageCache(imageCacheMax)},
			updResult:     core.NewSignal(cx, updateResult{}),
			update:        popupUpdateState{sig: core.NewSignal(cx, false)},
			deps:          &mockPlatformDeps{}, // P7-8.4：测试注入 mock
		}
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}))
	app.Settle()

	// 初始：系统亮色，Theme=system → cx.Dark() 应为 false
	if cxDark := st.cx.Dark(); cxDark {
		t.Fatalf("初始系统亮色 + Theme=system，cx.Dark() 应为 false，实际 true")
	}

	// 模拟偏好设置保存主题为 dark：写盘 → reloadSettings
	app.Post(func() {
		s := settings.Load()
		s.Theme = "dark"
		if err := settings.Save(s); err != nil {
			t.Fatalf("保存设置失败: %v", err)
		}
		st.reloadSettings()
	})
	app.Settle()

	// 修复后：reloadSettings 调用 cx.SetAppearance(AppearanceDark)，
	// cx.Dark() 应返回 true
	if cxDark := st.cx.Dark(); !cxDark {
		t.Fatal("设置 Theme=dark 并 reloadSettings 后，cx.Dark() 应为 true（应用级外观应跟随主题设置），实际 false")
	}

	// 再切换回 light
	app.Post(func() {
		s := settings.Load()
		s.Theme = "light"
		_ = settings.Save(s)
		st.reloadSettings()
	})
	app.Settle()

	if cxDark := st.cx.Dark(); cxDark {
		t.Fatal("设置 Theme=light 并 reloadSettings 后，cx.Dark() 应为 false，实际 true")
	}

	// 切换回 system（跟随系统亮色）
	app.Post(func() {
		s := settings.Load()
		s.Theme = "system"
		_ = settings.Save(s)
		st.reloadSettings()
	})
	app.Settle()

	if cxDark := st.cx.Dark(); cxDark {
		t.Fatal("设置 Theme=system 并 reloadSettings 后（系统亮色），cx.Dark() 应为 false，实际 true")
	}
}
