package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefault(t *testing.T) {
	s := Default()
	if s.MaxItems != 200 {
		t.Errorf("expected MaxItems=200, got %d", s.MaxItems)
	}
	if s.CheckIntervalMS != 500 {
		t.Errorf("expected CheckIntervalMS=500, got %d", s.CheckIntervalMS)
	}
	if s.SearchMode != "exact" {
		t.Errorf("expected SearchMode=exact, got %q", s.SearchMode)
	}
	if !s.ShowTitle {
		t.Error("expected ShowTitle=true")
	}
	if !s.ShowFooter {
		t.Error("expected ShowFooter=true")
	}
	if s.HotkeyStr != "shift+cmd+c" {
		t.Errorf("expected HotkeyStr=shift+cmd+c, got %q", s.HotkeyStr)
	}
	if s.PopupWidth != 450 {
		t.Errorf("expected PopupWidth=450, got %f", s.PopupWidth)
	}
	if s.PopupHeight != 800 {
		t.Errorf("expected PopupHeight=800, got %f", s.PopupHeight)
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	// Override configPath by setting HOME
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

	// No settings file exists — should return defaults
	s := Load()
	if s.MaxItems != 200 {
		t.Errorf("expected default MaxItems=200, got %d", s.MaxItems)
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

	// Should fall back to defaults without panicking
	s := Load()
	if s.MaxItems != 200 {
		t.Errorf("expected default MaxItems=200 on malformed, got %d", s.MaxItems)
	}
}

func TestHotkey(t *testing.T) {
	s := Default()
	if s.Hotkey() != "shift+cmd+c" {
		t.Errorf("expected Hotkey()=shift+cmd+c, got %q", s.Hotkey())
	}
}
