// Package logpath 提供跨平台的日志目录路径。
//
// macOS:  ~/Library/Logs/swallowpaste/
// Windows: %LOCALAPPDATA%/swallowpaste/logs/
// Linux:   $XDG_STATE_HOME/swallowpaste/ 或 ~/.local/state/swallowpaste/
package logpath

import (
	"os"
	"path/filepath"
	"runtime"
)

// LogDir 返回当前平台的日志目录路径，获取失败返回空串。
// 调用方负责 MkdirAll 创建目录。
func LogDir() string {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		return filepath.Join(home, "Library", "Logs", "swallowpaste")
	case "windows":
		base := os.Getenv("LOCALAPPDATA") // UserConfigDir 返回 Roaming 的 %AppData%，日志应落 Local
		if base == "" {
			var err error
			if base, err = os.UserConfigDir(); err != nil || base == "" {
				return ""
			}
		}
		return filepath.Join(base, "swallowpaste", "logs")
	default: // Linux 等 Unix-like
		// XDG_STATE_HOME 优先，回退 ~/.local/state
		if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
			return filepath.Join(xdg, "swallowpaste")
		}
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		return filepath.Join(home, ".local", "state", "swallowpaste")
	}
}
