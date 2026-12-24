// appicon.go 补充测试：扫描表持久化加载、构建单飞、就绪回调语义、负缓存与越界路径。
package appicon

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// isolateCacheDir 把 UserCacheDir 来源重定向到临时目录（各平台环境变量不同）。
func isolateCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LOCALAPPDATA", dir)
	case "darwin":
		t.Setenv("HOME", dir)
	default:
		t.Setenv("XDG_CACHE_HOME", dir)
		t.Setenv("HOME", dir)
	}
	return dir
}

// TestSaveScanTableErrors 空路径直接 ErrInvalid；目录不可创建时返回错误而非 panic。
func TestSaveScanTableErrors(t *testing.T) {
	if err := saveScanTableTo("", map[string]string{"a": "b"}); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("空路径应返回 os.ErrInvalid，got %v", err)
	}
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveScanTableTo(filepath.Join(blocker, "scan_table.json"), map[string]string{"a": "b"}); err == nil {
		t.Fatal("目录不可创建时应返回错误")
	}
}

// TestEnsureTableFromPersisted 持久化扫描表存在时直接就绪，不启动后台构建。
func TestEnsureTableFromPersisted(t *testing.T) {
	isolateCacheDir(t)
	resetTableForTest()
	t.Cleanup(resetTableForTest)

	p := tableCachePath()
	if p == "" {
		t.Fatal("隔离环境下 tableCachePath 不应为空")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"com.test.persisted":"/Applications/Persisted.app"}`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	m := ensureTable()
	if m == nil || m["com.test.persisted"] != "/Applications/Persisted.app" {
		t.Fatalf("应加载持久化扫描表，got %v", m)
	}
	if ensureTable() == nil {
		t.Fatal("就绪后应持续返回非 nil 表")
	}
}

// TestEnsureTableAlreadyBuilding 构建进行中再次调用：立即返回 nil，不重复启动链。
func TestEnsureTableAlreadyBuilding(t *testing.T) {
	resetTableForTest()
	t.Cleanup(resetTableForTest)

	table.mu.Lock()
	table.m = nil
	table.loading = true
	table.mu.Unlock()

	if got := ensureTable(); got != nil {
		t.Fatalf("构建进行中应返回 nil，got %v", got)
	}
}

// TestSetReadyCallbackSemantics 表已就绪时同步回调；未就绪时挂起，fillTable 完成后触发一次。
func TestSetReadyCallbackSemantics(t *testing.T) {
	setTableForTest(map[string]string{"com.a": "/a"})
	t.Cleanup(resetTableForTest)
	called := false
	SetReadyCallback(func() { called = true })
	if !called {
		t.Fatal("表已就绪时 SetReadyCallback 应立即同步回调")
	}

	resetTableForTest()
	called = false
	SetReadyCallback(func() { called = true })
	fillTable(map[string]string{"com.b": "/b"})
	if !called {
		t.Fatal("构建完成后应触发就绪回调")
	}
	if ensureTable() == nil {
		t.Fatal("fillTable 后扫描表应就绪")
	}
}

// TestFillTableFailureKeepsRetryable 构建产出空表（扫描失败）：置表、清构建标志，保持可重试。
func TestFillTableFailureKeepsRetryable(t *testing.T) {
	resetTableForTest()
	t.Cleanup(resetTableForTest)
	fillTable(nil)
	table.mu.RLock()
	loading := table.loading
	table.mu.RUnlock()
	if loading {
		t.Fatal("fillTable 后 loading 应为 false")
	}
}

// TestNameAndAppsBeforeReady 渲染路径在未预热时必须非阻塞返回空值。
func TestNameAndAppsBeforeReady(t *testing.T) {
	namesMu.Lock()
	oldNames, oldApps, oldLoading, oldCb := namesTable, appsTable, namesLoading, onNamesReady
	namesTable, appsTable, namesLoading, onNamesReady = nil, nil, false, nil
	namesMu.Unlock()
	t.Cleanup(func() {
		namesMu.Lock()
		namesTable, appsTable, namesLoading, onNamesReady = oldNames, oldApps, oldLoading, oldCb
		namesMu.Unlock()
	})

	if got := Name("com.any"); got != "" {
		t.Fatalf("未预热时 Name 应返回空串，got %q", got)
	}
	if got := Apps(); got != nil {
		t.Fatalf("未预热时 Apps 应返回 nil，got %v", got)
	}
}

// TestSetNamesReadyCallbackImmediate 名单已就绪时 SetNamesReadyCallback 立即同步回调。
func TestSetNamesReadyCallbackImmediate(t *testing.T) {
	namesMu.Lock()
	oldNames, oldApps, oldLoading, oldCb := namesTable, appsTable, namesLoading, onNamesReady
	namesMu.Unlock()
	t.Cleanup(func() {
		namesMu.Lock()
		namesTable, appsTable, namesLoading, onNamesReady = oldNames, oldApps, oldLoading, oldCb
		namesMu.Unlock()
	})

	Prime([]AppEntry{{BundleID: "com.test.cb", Name: "回调"}})
	called := false
	SetNamesReadyCallback(func() { called = true })
	if !called {
		t.Fatal("名单已就绪时应立即回调")
	}
}

// TestWarmPNGFailureMarksNegativeCache 解析失败后写入负缓存；二次调用直接命中不再派生。
func TestWarmPNGFailureMarksNegativeCache(t *testing.T) {
	const id = "../invalid-bundle-id"
	memIcons.Delete(id)
	pngFailed.Delete(id)
	pngWarming.Delete(id)
	t.Cleanup(func() {
		memIcons.Delete(id)
		pngFailed.Delete(id)
		pngWarming.Delete(id)
	})

	WarmPNG(id)

	deadline := time.After(5 * time.Second)
	for {
		if _, failed := pngFailed.Load(id); failed {
			break
		}
		select {
		case <-deadline:
			t.Fatal("解析失败后应写入负缓存")
		case <-time.After(10 * time.Millisecond):
		}
	}
	WarmPNG(id) // 命中负缓存直接返回
	if data, err := PNG(id); err != nil || data != nil {
		t.Fatalf("负缓存命中应返回 nil, nil，got %v, %v", data, err)
	}
}

// TestEnsureTableStartsBackgroundBuildWhenCacheEmpty 持久化表为空（{}）时启动后台构建：ensureTable 立即返回 nil，完成后触发就绪回调；构建入口注入固定表，只验「启动-回调」语义（真实扫描逐应用起 plutil，耗时取决于本机应用清单）。
func TestEnsureTableStartsBackgroundBuildWhenCacheEmpty(t *testing.T) {
	isolateCacheDir(t)
	resetTableForTest()
	t.Cleanup(resetTableForTest)

	prevBuild := scanBuild
	scanBuild = func() map[string]string { return map[string]string{"com.test.app": "/tmp/test.app"} }
	t.Cleanup(func() { scanBuild = prevBuild })

	p := tableCachePath()
	if p == "" {
		t.Fatal("隔离环境下 tableCachePath 不应为空")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	ready := make(chan struct{}, 1)
	SetReadyCallback(func() { ready <- struct{}{} })

	if m := ensureTable(); m != nil {
		t.Fatalf("空持久化表应启动后台构建并立即返回 nil，got %v", m)
	}
	select {
	case <-ready:
	case <-time.After(60 * time.Second):
		t.Fatal("等待后台构建就绪回调超时")
	}
	if got := ensureTable(); got["com.test.app"] != "/tmp/test.app" {
		t.Fatalf("构建完成后再取应命中注入表，got %v", got)
	}
}

// TestDesktopDirsExplicitXDG 测试显式 XDG_DATA_HOME / XDG_DATA_DIRS 设置；filepath.SplitList 在 Windows 上用 ';' 而非 ':'，跨平台环境变量值不具可移植性，仅测当前平台可解析的格式。
func TestDesktopDirsExplicitXDG(t *testing.T) {
	home := t.TempDir()
	sep := string([]rune{filepath.ListSeparator}) // ':' on Unix, ';' on Windows
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg-data-home"))
	t.Setenv("XDG_DATA_DIRS", filepath.Join(home, "dir1")+sep+filepath.Join(home, "dir2"))
	want := []string{
		filepath.Join(home, "xdg-data-home"),
		filepath.Join(home, "dir1"),
		filepath.Join(home, "dir2"),
		"/var/lib/flatpak/exports/share",
	}
	if got := desktopDirs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("desktopDirs = %v, want %v", got, want)
	}
}

// TestDesktopDirsDefaultFallback 测试无 XDG_DATA_HOME 时回退 ~/.local/share，无 XDG_DATA_DIRS 时使用默认 "/usr/local/share:/usr/share"。
func TestDesktopDirsDefaultFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", "")
	switch runtime.GOOS {
	case "windows":
		t.Setenv("USERPROFILE", home)
	default:
		t.Setenv("HOME", home)
	}
	want := []string{filepath.Join(home, ".local", "share")}
	want = append(want, filepath.SplitList("/usr/local/share:/usr/share")...)
	want = append(want, "/var/lib/flatpak/exports/share")
	if got := desktopDirs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("desktopDirs(缺省) = %v, want %v", got, want)
	}
}

// TestCacheDirErrorFallbacks UserCacheDir 失败时 tableCachePath 返回空、cachePath 返回错误。
func TestCacheDirErrorFallbacks(t *testing.T) {
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LOCALAPPDATA", "")
	case "darwin":
		t.Setenv("HOME", "")
	default:
		t.Setenv("XDG_CACHE_HOME", "")
		t.Setenv("HOME", "")
	}
	if got := tableCachePath(); got != "" {
		t.Fatalf("UserCacheDir 失败时 tableCachePath 应返回空串，got %q", got)
	}
	if _, err := cachePath("com.apple.finder"); err == nil {
		t.Fatal("UserCacheDir 失败时 cachePath 应返回错误")
	}
}
