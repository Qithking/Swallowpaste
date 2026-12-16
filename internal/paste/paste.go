// Package paste 把内容粘贴到之前聚焦的应用（模拟粘贴按键），调用前需确保内容已写入系统剪贴板。按平台分发：macOS 走 osascript 系统事件（需辅助功能权限）；Windows 走 user32 keybd_event（无需权限）；Linux 走 xdotool（X11）/ydotool（Wayland）外部工具。
package paste
