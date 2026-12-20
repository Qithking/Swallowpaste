// settings.go 补充测试：clamp 越界校正、损坏文件覆盖前备份、MkdirAll 失败、UserConfigDir 失败回退。
package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestLoadClampsInvalidValues Load 入口 clamp：非法值回落默认/下限。
func TestLoadClampsInvalidValues(t *testing.T) {
	isolateConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(configPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "max_items: -5\ncheck_interval_ms: 100\nclear_history_days: -3\n"
	if err := os.WriteFile(configPath(), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	s := Load()
	def := Default()
	if s.MaxItems != def.MaxItems {
		t.Errorf("MaxItems<=0 应回落默认 %d，got %d", def.MaxItems, s.MaxItems)
	}
	if s.CheckIntervalMS != 200 {
		t.Errorf("CheckIntervalMS<200 应收敛到下限 200，got %d", s.CheckIntervalMS)
	}
	if s.ClearHistoryDays != 0 {
		t.Errorf("ClearHistoryDays<0 应收敛到 0，got %d", s.ClearHistoryDays)
	}
}

// TestLoadKeepsValidCustomValues 合法自定义值不被 clamp 误改（防回归）。
func TestLoadKeepsValidCustomValues(t *testing.T) {
	isolateConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(configPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "max_items: 42\ncheck_interval_ms: 500\nclear_history_days: 9\n"
	if err := os.WriteFile(configPath(), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	s := Load()
	if s.MaxItems != 42 || s.CheckIntervalMS != 500 || s.ClearHistoryDays != 9 {
		t.Fatalf("合法自定义值被误改: %+v", s)
	}
}

// TestSaveBacksUpCorruptFile 覆盖前发现盘上文件损坏且无备份：先备份到 .corrupt 再原子替换；
// 备份已存在时不重复备份（保留首个损坏内容，便于用户恢复最初现场）。
func TestSaveBacksUpCorruptFile(t *testing.T) {
	isolateConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(configPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath(), []byte("first: [corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Save(Default()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	backup := configPath() + ".corrupt"
	first, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("损坏文件应备份到 .corrupt: %v", err)
	}
	if string(first) != "first: [corrupt" {
		t.Fatalf(".corrupt 内容不符: %q", first)
	}

	// 已有备份：再次写入坏文件并保存，不应覆盖首个备份
	if err := os.WriteFile(configPath(), []byte("second: [corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Save(Default()); err != nil {
		t.Fatalf("二次 Save: %v", err)
	}
	second, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("备份丢失: %v", err)
	}
	if string(second) != "first: [corrupt" {
		t.Fatalf(".corrupt 不应被二次坏文件覆盖，got %q", second)
	}
}

// TestSaveMkdirAllFailure 配置目录无法创建（父路径是普通文件）时应返回错误而非 panic。
func TestSaveMkdirAllFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", blocker)
	case "darwin":
		t.Setenv("HOME", blocker)
	default:
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(blocker, "xdg"))
	}
	if err := Save(Default()); err == nil {
		t.Fatal("配置目录不可创建时应返回错误")
	}
}

// TestConfigPathUserConfigDirError UserConfigDir 失败时回退 os.TempDir()。
func TestConfigPathUserConfigDirError(t *testing.T) {
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", "")
	case "darwin":
		t.Setenv("HOME", "")
	default:
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("HOME", "")
	}
	got := configPath()
	want := filepath.Join(os.TempDir(), "swallowpaste", "settings.yaml")
	if got != want {
		t.Fatalf("UserConfigDir 失败应回退 TempDir：got %q, want %q", got, want)
	}
}
