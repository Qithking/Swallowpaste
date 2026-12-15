// settings.go 存取测试：Default 基线、YAML 保存加载往返、配置缺失/损坏回退默认值、快捷键与高级项默认值及持久化。
// 用临时目录构造 settings.yaml 隔离真实配置。
package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefault(t *testing.T) {
	s := Default()
	if s.MaxItems != 100 {
		t.Errorf("expected MaxItems=100, got %d", s.MaxItems)
	}
	if s.CheckIntervalMS != 250 {
		t.Errorf("expected CheckIntervalMS=250, got %d", s.CheckIntervalMS)
	}
	if s.SearchMode != "exact" {
		t.Errorf("expected SearchMode=exact, got %q", s.SearchMode)
	}
	if s.ImageHeight != 50 {
		t.Errorf("expected ImageHeight=50, got %f", s.ImageHeight)
	}
	if s.PanelOpacity != 0.92 {
		t.Errorf("expected PanelOpacity=0.92, got %f", s.PanelOpacity)
	}
	if s.ShowTitle {
		t.Error("expected ShowTitle=false (用户要求默认不显示应用名称)")
	}
	if !s.ShowFooter {
		t.Error("expected ShowFooter=true")
	}
	if s.HotkeyStr != "shift+cmd+c" {
		t.Errorf("expected HotkeyStr=shift+cmd+c, got %q", s.HotkeyStr)
	}
	if s.PopupWidth != 350 {
		t.Errorf("expected PopupWidth=350, got %f", s.PopupWidth)
	}
	// PopupHeight 为面板最大高度，默认 500（把手可调）
	if s.PopupHeight != 500 {
		t.Errorf("expected PopupHeight=500, got %f", s.PopupHeight)
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	// 设置 HOME 重定向 configPath
	oldHome := os.Getenv("HOME")
	os.Setenv("HOME", dir)
	defer os.Setenv("HOME", oldHome)

	original := Default()
	original.MaxItems = 50
	original.SearchMode = "fuzzy"
	original.ShowTitle = false
	original.PopupWidth = 400
	original.PopupHeight = 600

	if err := Save(original); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded := Load()
	if loaded.MaxItems != 50 {
		t.Errorf("expected MaxItems=50, got %d", loaded.MaxItems)
	}
	if loaded.SearchMode != "fuzzy" {
		t.Errorf("expected SearchMode=fuzzy, got %q", loaded.SearchMode)
	}
	if loaded.ShowTitle {
		t.Error("expected ShowTitle=false")
	}
	if loaded.PopupWidth != 400 {
		t.Errorf("expected PopupWidth=400, got %f", loaded.PopupWidth)
	}
	if loaded.PopupHeight != 600 {
		t.Errorf("expected PopupHeight=600, got %f", loaded.PopupHeight)
	}
}

func TestLoadMissing(t *testing.T) {
	dir := t.TempDir()
	oldHome := os.Getenv("HOME")
	os.Setenv("HOME", dir)
	defer os.Setenv("HOME", oldHome)

	// 配置文件不存在：返回默认值
	s := Load()
	if s.MaxItems != 100 {
		t.Errorf("expected default MaxItems=100, got %d", s.MaxItems)
	}
}

func TestLoadMalformed(t *testing.T) {
	dir := t.TempDir()
	oldHome := os.Getenv("HOME")
	os.Setenv("HOME", dir)
	defer os.Setenv("HOME", oldHome)

	cfgDir := filepath.Join(dir, "Library", "Application Support", "swallowpaste")
	os.MkdirAll(cfgDir, 0o755)
	os.WriteFile(filepath.Join(cfgDir, "settings.yaml"), []byte("invalid: yaml: ["), 0o644)

	// 损坏时回退默认值不 panic
	s := Load()
	if s.MaxItems != 100 {
		t.Errorf("expected default MaxItems=100 on malformed, got %d", s.MaxItems)
	}
}

func TestHotkey(t *testing.T) {
	s := Default()
	if s.Hotkey() != "shift+cmd+c" {
		t.Errorf("expected Hotkey()=shift+cmd+c, got %q", s.Hotkey())
	}
}

// TestDefaultAdvanced 验证 §13 新增字段的默认值。
func TestDefaultAdvanced(t *testing.T) {
	s := Default()

	// §13.1 General
	if !s.CheckForUpdatesAuto {
		t.Error("expected CheckForUpdatesAuto=true")
	}
	if s.UpdateChannel != "github" {
		t.Errorf("expected UpdateChannel=github, got %q", s.UpdateChannel)
	}
	if s.PinHotkey != "alt+p" {
		t.Errorf("expected PinHotkey=alt+p, got %q", s.PinHotkey)
	}
	if s.DeleteHotkey != "alt+backspace" {
		t.Errorf("expected DeleteHotkey=alt+backspace, got %q", s.DeleteHotkey)
	}
	if s.PreviewHotkey != "ctrl+space" {
		t.Errorf("expected PreviewHotkey=ctrl+space, got %q", s.PreviewHotkey)
	}

	// §13.2 Appearance
	if s.Theme != "system" {
		t.Errorf("expected Theme=system, got %q", s.Theme)
	}
	if s.MenuIcon != "app" {
		t.Errorf("expected MenuIcon=app, got %q", s.MenuIcon)
	}
	if s.PopupPosition != "cursor" {
		t.Errorf("expected PopupPosition=cursor, got %q", s.PopupPosition)
	}
	if s.PinPosition != "top" {
		t.Errorf("expected PinPosition=top, got %q", s.PinPosition)
	}
	if s.HighlightMatches != "bold" {
		t.Errorf("expected HighlightMatches=bold, got %q", s.HighlightMatches)
	}
	if !s.ShowSpecialSymbols {
		t.Error("expected ShowSpecialSymbols=true")
	}
	if !s.ShowMenuIcon {
		t.Error("expected ShowMenuIcon=true")
	}
	if !s.ShowSearchField {
		t.Error("expected ShowSearchField=true")
	}
	if !s.ShowHexColorSwatch {
		t.Error("expected ShowHexColorSwatch=true")
	}

	// §13.3 Storage
	if !s.SaveFiles {
		t.Error("expected SaveFiles=true")
	}
	if !s.SaveImages {
		t.Error("expected SaveImages=true")
	}
	if !s.SaveText {
		t.Error("expected SaveText=true")
	}
	if s.SortBy != "last_copy" {
		t.Errorf("expected SortBy=last_copy, got %q", s.SortBy)
	}

	// §13.5 Advanced
	if s.IgnoreEvents {
		t.Error("expected IgnoreEvents=false")
	}
	if s.ClearHistoryOnQuit {
		t.Error("expected ClearHistoryOnQuit=false")
	}
	if s.ClearHistoryDays != 1 {
		t.Errorf("expected ClearHistoryDays=1, got %d", s.ClearHistoryDays)
	}
}

// TestSaveLoadAdvanced 验证 §13 新增字段的持久化。
func TestSaveLoadAdvanced(t *testing.T) {
	dir := t.TempDir()
	oldHome := os.Getenv("HOME")
	os.Setenv("HOME", dir)
	defer os.Setenv("HOME", oldHome)

	original := Default()
	original.IgnoreEvents = true
	original.SortBy = "copy_count"
	original.PopupPosition = "screen"
	original.PinHotkey = "alt+x"
	original.UpdateChannel = "proxy"
	original.Theme = "dark"
	original.MenuIcon = "scissors"
	original.ClearHistoryDays = 7

	// 粘贴增强（r108 ⑦⑧）
	original.CopyAsPlainText = true
	original.PasteQueue = true
	original.PasteQueueHotkey = "shift+cmd+x"

	if err := Save(original); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded := Load()
	if !loaded.IgnoreEvents {
		t.Error("expected IgnoreEvents=true after load")
	}
	if loaded.SortBy != "copy_count" {
		t.Errorf("expected SortBy=copy_count, got %q", loaded.SortBy)
	}
	if loaded.PopupPosition != "screen" {
		t.Errorf("expected PopupPosition=screen, got %q", loaded.PopupPosition)
	}
	if loaded.PinHotkey != "alt+x" {
		t.Errorf("expected PinHotkey=alt+x, got %q", loaded.PinHotkey)
	}
	if loaded.UpdateChannel != "proxy" {
		t.Errorf("expected UpdateChannel=proxy, got %q", loaded.UpdateChannel)
	}
	if loaded.Theme != "dark" {
		t.Errorf("expected Theme=dark, got %q", loaded.Theme)
	}
	if loaded.MenuIcon != "scissors" {
		t.Errorf("expected MenuIcon=scissors, got %q", loaded.MenuIcon)
	}

	// 粘贴增强（r108 ⑦⑧）持久化回读
	if !loaded.CopyAsPlainText {
		t.Error("expected CopyAsPlainText=true after load")
	}
	if !loaded.PasteQueue {
		t.Error("expected PasteQueue=true after load")
	}
	if loaded.PasteQueueHotkey != "shift+cmd+x" {
		t.Errorf("expected PasteQueueHotkey=shift+cmd+x, got %q", loaded.PasteQueueHotkey)
	}
	if loaded.ClearHistoryDays != 7 {
		t.Errorf("expected ClearHistoryDays=7, got %d", loaded.ClearHistoryDays)
	}
}
