// 系统外观切换（跟随系统）回归测试：平台只把新环境下发到窗口 surface 树，面板/偏好页/托盘图标须读取窗口作用域环境。
package ui

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

func TestSystemAppearanceChangeUpdatesPopupAndTrayIcon(t *testing.T) {
	isolateUserConfigDir(t)
	lightIcon := []byte{0x89, 'P', 'N', 'G', 0x01}
	darkIcon := []byte{0x89, 'P', 'N', 'G', 0x02}
	var st *PopupState

	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目")})
		st.s.Theme = "system"
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		desktop.OpenWindow(cx, desktop.WindowOptions{Title: "theme-probe", Width: 360, Height: 480}, func(wcx *core.Scope) core.Node {
			st.panelScope = wcx
			return st.buildContent(wcx)
		})
		tray := desktop.NewTray(cx, desktop.TrayOptions{Title: "theme-probe-tray", Icon: lightIcon})
		(&PopupPanel{state: st}).WatchMenuIcon(cx, tray, TrayIcons{Light: lightIcon, Dark: darkIcon})
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}))
	t.Cleanup(func() {
		if st != nil && st.store != nil {
			st.store.Close()
		}
	})
	app.Settle()

	if got := app.Tray("title:theme-probe-tray").Icon; !bytes.Equal(got, lightIcon) {
		t.Fatalf("初始亮色托盘图标不符：%x", got)
	}
	if got := st.textPrimary(); got != textPrimaryLight {
		t.Fatalf("初始亮色文字色不符：%v", got)
	}
	cardBg := func() core.Color {
		column := app.Surface("title:theme-probe").Find("id:mainColumn")
		if column == nil || column.Parent == nil {
			t.Fatal("未找到面板主列容器")
		}
		return column.Parent.Style.Background
	}
	lightBg := cardBg()

	// 模拟系统切到深色：仅窗口 surface 环境变化（与平台 refresh 下发路径一致）
	app.SetWindowEnvironment("theme-probe", func(env *core.Environment) { env.Dark = true })

	if got := app.Tray("title:theme-probe-tray").Icon; !bytes.Equal(got, darkIcon) {
		t.Fatalf("系统切深色后托盘图标应切暗色，实际：%x", got)
	}
	if got := st.textPrimary(); got != textPrimaryDark {
		t.Fatalf("系统切深色后面板文字色应为暗色，实际：%v", got)
	}
	if darkBg := cardBg(); darkBg == lightBg {
		t.Fatalf("系统切深色后面板衬底色应重渲染为暗色，实际未变化：%v", darkBg)
	}

	// 切回浅色同样跟随
	app.SetWindowEnvironment("theme-probe", func(env *core.Environment) { env.Dark = false })

	if got := app.Tray("title:theme-probe-tray").Icon; !bytes.Equal(got, lightIcon) {
		t.Fatalf("系统切回浅色后托盘图标应切亮色，实际：%x", got)
	}
	if got := st.textPrimary(); got != textPrimaryLight {
		t.Fatalf("系统切回浅色后面板文字色应为亮色，实际：%v", got)
	}
	if got := cardBg(); got != lightBg {
		t.Fatalf("系统切回浅色后面板衬底色应恢复亮色，实际：%v", got)
	}

	// 强制主题优先于系统外观（面板作用域下同样生效）
	app.SetWindowEnvironment("theme-probe", func(env *core.Environment) { env.Dark = true })
	st.cx.SetAppearance(core.AppearanceLight)
	if got := st.textPrimary(); got != textPrimaryLight {
		t.Fatalf("强制亮色主题应覆盖系统深色，实际：%v", got)
	}
	if got := app.Tray("title:theme-probe-tray").Icon; !bytes.Equal(got, lightIcon) {
		t.Fatalf("强制亮色主题下托盘图标应为亮色，实际：%x", got)
	}
	st.cx.SetAppearance(core.AppearanceDark)
	if got := st.textPrimary(); got != textPrimaryDark {
		t.Fatalf("强制暗色主题应生效，实际：%v", got)
	}
	st.cx.SetAppearance(core.AppearanceSystem)
	if got := st.textPrimary(); got != textPrimaryDark {
		t.Fatalf("恢复跟随系统后应回到面板环境深色，实际：%v", got)
	}
}

func TestSystemAppearanceChangeUpdatesPreferencesPalette(t *testing.T) {
	isolateUserConfigDir(t)
	var ps *prefsState
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		ps = newPrefsState(cx, settings.Default())
		desktop.OpenWindow(cx, desktop.WindowOptions{Title: "prefs-probe", Width: 640, Height: 600}, func(wcx *core.Scope) core.Node {
			ps.surfaceScope = wcx
			return ps.pasteAutoRow(nsui.SettingsItem{Title: "自动粘贴", Description: "说明"}, "prefs-paste-row")
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}))
	app.Settle()

	titleColor := func() core.Color {
		node := app.Surface("title:prefs-probe").Find("text:自动粘贴")
		if node == nil {
			t.Fatal("未找到偏好页自定义行标题")
		}
		return node.TextStyle.Color
	}
	lightColor := titleColor()

	app.SetWindowEnvironment("prefs-probe", func(env *core.Environment) { env.Dark = true })

	if got := titleColor(); got == lightColor {
		t.Fatalf("系统切深色后偏好页自定义行文字色应跟随变化，实际未变：%v", got)
	}
	if !ps.prefDark(nil) {
		t.Fatal("系统切深色后偏好页背景暗色判定应为真")
	}
}
