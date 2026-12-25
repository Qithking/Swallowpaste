//go:build darwin

// macOS 专属补充测试：以 PATH 注入假 plutil/mdfind/sips，在无真机依赖的 CI 上覆盖扫描链路、Spotlight 定位分支与 WarmPNG→pngUncached→sips→落缓存的完整成功链。
package appicon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// installFakeTool 在临时目录放置可执行脚本并置于 PATH 首位。
func installFakeTool(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// fakePlutilScript 生成假 plutil 脚本：zhName 决定本地化查询回中文名（否则回空表），mainApp 决定主 plist 按路径推导条目（否则回空表）。
func fakePlutilScript(zhName, mainApp bool) string {
	zh := `    printf '{}'; exit 0`
	if zhName {
		zh = `    [ -f "$last" ] || { printf '{}'; exit 0; }
    printf '{"CFBundleDisplayName":"%s"}' "$FAKE_ZH_NAME"; exit 0`
	}
	main := `printf '{}'`
	if mainApp {
		main = `d=$(dirname "$last"); d=$(dirname "$d"); app=$(basename "$d"); app=${app%.app}
printf '{"CFBundleIdentifier":"com.test.%s","CFBundleName":"%s"}' "$app" "$app"`
	}
	return "#!/bin/sh\nfor last; do :; done\ncase \"$last\" in\n  *InfoPlist.strings)\n" + zh + ";;\nesac\n" + main + "\n"
}

// TestPlistInfoFailureBranches plutil 输出非法 JSON / 进程失败：均返回空串，不 panic。
func TestPlistInfoFailureBranches(t *testing.T) {
	plist := filepath.Join(t.TempDir(), "Info.plist")

	installFakeTool(t, "plutil", `#!/bin/sh
echo not-json
`)
	if id, dn, bn := plistInfo(plist); id != "" || dn != "" || bn != "" {
		t.Fatalf("非法 JSON 应返回空值，got (%q,%q,%q)", id, dn, bn)
	}

	installFakeTool(t, "plutil", `#!/bin/sh
exit 1
`)
	if id, dn, bn := plistInfo(plist); id != "" || dn != "" || bn != "" {
		t.Fatalf("plutil 失败应返回空值，got (%q,%q,%q)", id, dn, bn)
	}
}

// TestLocalizedAppNameFallbacks zh_CN 本地化目录命中显示名；无本地化目录返回空串。
func TestLocalizedAppNameFallbacks(t *testing.T) {
	installFakeTool(t, "plutil", fakePlutilScript(true, false))
	t.Setenv("FAKE_ZH_NAME", "中文应用")

	app := filepath.Join(t.TempDir(), "Loc.app")
	res := filepath.Join(app, "Contents", "Resources", "zh_CN.lproj")
	if err := os.MkdirAll(res, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res, "InfoPlist.strings"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := localizedAppName(app); got != "中文应用" {
		t.Fatalf("zh_CN 本地化名应命中，got %q", got)
	}

	empty := filepath.Join(t.TempDir(), "Empty.app")
	if err := os.MkdirAll(filepath.Join(empty, "Contents", "Resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := localizedAppName(empty); got != "" {
		t.Fatalf("无本地化目录应返回空串，got %q", got)
	}
}

// TestAppsFromDirsWithFakePlutil 扫描目录树（含一层子目录）→ 解析 Info.plist → 去重排序投影应用列表。
func TestAppsFromDirsWithFakePlutil(t *testing.T) {
	root := t.TempDir()
	mkApp := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Join(p, "Contents", "Resources"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "Contents", "Info.plist"), []byte("plist"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkApp("Fake.app")
	mkApp("Sub.app")
	mkApp("Nested/Deep.app")
	mkApp("Local.app")
	zhDir := filepath.Join(root, "Local.app", "Contents", "Resources", "zh-Hans.lproj")
	if err := os.MkdirAll(zhDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zhDir, "InfoPlist.strings"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	installFakeTool(t, "plutil", fakePlutilScript(true, true))
	t.Setenv("FAKE_ZH_NAME", "本地应用")

	got := appsFromDirs([]string{root})
	if len(got) != 4 {
		t.Fatalf("应扫出 4 个应用（含一层子目录），got %d: %+v", len(got), got)
	}
	// 按显示名排序：ASCII 在前，中文在后
	wantOrder := []string{"Deep", "Fake", "Sub", "本地应用"}
	for i, want := range wantOrder {
		if got[i].Name != want {
			t.Errorf("apps[%d].Name = %q, want %q（全表 %+v）", i, got[i].Name, want, got)
		}
	}
	if got[2].BundleID != "com.test.Sub" {
		t.Errorf("bundle id 解析不符: %+v", got[2])
	}
}

// TestLocateAppMdfindBranch 扫描表未命中回退 mdfind 取首个 .app 命中；输出无 .app / mdfind 失败 / 非法 bundle id 均安全返回空串，表命中优先于 Spotlight。
func TestLocateAppMdfindBranch(t *testing.T) {
	resetTableForTest()
	t.Cleanup(resetTableForTest)
	setTableForTest(map[string]string{}) // 就绪但无目标 id

	installFakeTool(t, "mdfind", `#!/bin/sh
echo "$FAKE_MDFIND_OUT"
`)
	t.Setenv("FAKE_MDFIND_OUT", "/Applications/Found.app\n/other/file\n")
	if got := locateApp("com.test.found"); got != "/Applications/Found.app" {
		t.Fatalf("mdfind 应取首个 .app 命中，got %q", got)
	}

	t.Setenv("FAKE_MDFIND_OUT", "/Applications/NoSuffix\n")
	if got := locateApp("com.test.found"); got != "" {
		t.Fatalf("输出无 .app 应返回空串，got %q", got)
	}

	installFakeTool(t, "mdfind", `#!/bin/sh
exit 1
`)
	if got := locateApp("com.test.found"); got != "" {
		t.Fatalf("mdfind 失败应返回空串，got %q", got)
	}

	setTableForTest(map[string]string{"com.test.found": "/Seeded.app"})
	if got := locateApp("com.test.found"); got != "/Seeded.app" {
		t.Fatalf("表命中应直接返回，got %q", got)
	}

	// 非法 bundle id 不进查询串（防注入）
	if got := locateApp("../evil"); got != "" {
		t.Fatalf("非法 bundle id 应返回空串，got %q", got)
	}
}

// TestPngFromDesktopPlaceholder macOS 占位实现恒返回 nil（Linux 分发运行时不可达）。
func TestPngFromDesktopPlaceholder(t *testing.T) {
	if got := pngFromDesktop("anything"); got != nil {
		t.Fatalf("macOS 占位实现应返回 nil，got %d bytes", len(got))
	}
}

// TestWarmPNGResolvesAndNotifies 完整成功链：WarmPNG → pngUncached → 表定位 .app → findIconFile → 假 sips 转 PNG → 落磁盘缓存 → memIcons 缓存 + 就绪回调。
func TestWarmPNGResolvesAndNotifies(t *testing.T) {
	isolateCacheDir(t)

	root := t.TempDir()
	fakeApp := filepath.Join(root, "IconApp.app")
	resDir := filepath.Join(fakeApp, "Contents", "Resources")
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "icon.icns"), []byte("icns-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	installFakeTool(t, "sips", `#!/bin/sh
dst=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--out" ]; then shift; dst="$1"; fi
  shift
done
printf 'FAKE-PNG-DATA' > "$dst"
`)

	const id = "com.test.iconapp"
	memIcons.Delete(id)
	pngFailed.Delete(id)
	pngWarming.Delete(id)
	t.Cleanup(func() {
		resetTableForTest()
		memIcons.Delete(id)
		pngFailed.Delete(id)
		pngWarming.Delete(id)
		onPNGReadyMu.Lock()
		onPNGReady = nil
		onPNGReadyMu.Unlock()
	})

	setTableForTest(map[string]string{id: fakeApp})

	ready := make(chan string, 1)
	SetPNGReadyCallback(func(cbID string) { ready <- cbID })

	WarmPNG(id)

	select {
	case cbID := <-ready:
		if cbID != id {
			t.Fatalf("回调 id 应为 %q，got %q", id, cbID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("等待图标就绪回调超时")
	}

	data, err := PNG(id)
	if err != nil {
		t.Fatalf("PNG: %v", err)
	}
	if string(data) != "FAKE-PNG-DATA" {
		t.Fatalf("内存缓存内容不符: %q", data)
	}
	if b := pngFromCache(id); string(b) != "FAKE-PNG-DATA" {
		t.Fatalf("磁盘缓存内容不符: %q", b)
	}

	// memIcons 命中后二次 WarmPNG 直接返回，不再派生子进程
	WarmPNG(id)
}

// TestListInstalledApps 全盘扫描入口可调用并返回去重排序结果（后台 goroutine 专用，此处仅验证不 panic）；注入假 plutil，真实解析逐应用子进程的耗时随本机应用清单增长。
func TestListInstalledApps(t *testing.T) {
	installFakeTool(t, "plutil", fakePlutilScript(false, true))
	apps := ListInstalledApps()
	seen := make(map[string]struct{}, len(apps))
	for _, a := range apps {
		if _, dup := seen[a.BundleID]; dup {
			t.Fatalf("应用列表 bundle id 应去重，重复 %q", a.BundleID)
		}
		seen[a.BundleID] = struct{}{}
	}

	if tbl := buildScanTable(); tbl == nil {
		t.Fatal("buildScanTable 应返回非 nil 映射")
	}
}

// TestPngUncachedFailureBranches sips 转换失败、. app 无图标文件：均安全返回空。
func TestPngUncachedFailureBranches(t *testing.T) {
	isolateCacheDir(t)

	root := t.TempDir()
	resDir := func(name string) string {
		d := filepath.Join(root, name, "Contents", "Resources")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}

	sipsFail := resDir("SipsFail.app")
	if err := os.WriteFile(filepath.Join(sipsFail, "icon.icns"), []byte("icns"), 0o644); err != nil {
		t.Fatal(err)
	}
	installFakeTool(t, "sips", `#!/bin/sh
exit 1
`)
	setTableForTest(map[string]string{"com.test.sipsfail": filepath.Join(root, "SipsFail.app")})
	t.Cleanup(resetTableForTest)
	if b, err := pngUncached("com.test.sipsfail"); err != nil || b != nil {
		t.Fatalf("sips 失败应返回 nil, nil，got %v, %v", b, err)
	}

	noIcon := resDir("NoIcon.app")
	_ = noIcon
	setTableForTest(map[string]string{"com.test.noicon": filepath.Join(root, "NoIcon.app")})
	if b, err := pngUncached("com.test.noicon"); err != nil || b != nil {
		t.Fatalf("无图标应返回 nil, nil，got %v, %v", b, err)
	}

	// 缓存命中优先于子进程：预置同名缓存后即使 sips 不可用也直接返回
	const id = "com.test.cached"
	memIcons.Delete(id)
	dst, err := cachePath(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("CACHED-PNG"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memIcons.Delete(id) })
	b, err := pngUncached(id)
	if err != nil || string(b) != "CACHED-PNG" {
		t.Fatalf("磁盘缓存应优先命中，got %q, %v", b, err)
	}
}
