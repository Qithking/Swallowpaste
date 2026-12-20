package ui

// P1/P2 开机自启真值回读回归测试（注入 mockPlatformDeps 控制系统回读值，断言开关校正与失败 toast）。

import "testing"

// P1：打开偏好页时系统真值为「开」、配置显示为「关」，回读后开关应校正为开（仅改显示不写盘）。
func TestPrefsSyncLaunchAtLoginFromSystem(t *testing.T) {
	app, prefs, p := newPrefsTestApp(t)
	(p.deps.(*mockPlatformDeps)).launchActual = true

	app.Post(func() { prefs.launchAtLogin.Set(false) })
	app.Settle()
	app.Post(func() { prefs.syncLaunchAtLoginFromSystem(p) })
	app.Settle()

	if !prefs.launchAtLogin.Get() {
		t.Fatal("P1：系统真值为开时开关应被校正为开")
	}
}

// P2：期望开但回读为关（模拟注册失败），应弹出「开机自启未生效」告警。
func TestPrefsVerifyLaunchAtLoginFailureToast(t *testing.T) {
	app, prefs, p := newPrefsTestApp(t)
	(p.deps.(*mockPlatformDeps)).launchActual = false

	app.Post(func() { prefs.verifyLaunchAtLogin(p, true) })
	app.Settle()

	if !app.Exists("text:开机自启未生效") {
		t.Fatal("P2：期望与回读不符时应提示开机自启未生效")
	}
}

// P2：期望与回读一致时不应出现失败提示。
func TestPrefsVerifyLaunchAtLoginOKNoToast(t *testing.T) {
	app, prefs, p := newPrefsTestApp(t)
	(p.deps.(*mockPlatformDeps)).launchActual = true

	app.Post(func() { prefs.verifyLaunchAtLogin(p, true) })
	app.Settle()

	if app.Exists("text:开机自启未生效") {
		t.Fatal("P2：期望与回读一致时不应提示未生效")
	}
}
