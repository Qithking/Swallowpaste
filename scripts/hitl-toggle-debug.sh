#!/bin/bash
# HITL 调试脚本：用户点击托盘图标后，读取日志文件判断 bug 是否触发
# 用法：先启动应用，然后点击菜单栏托盘图标，再运行此脚本

LOG_FILE="$HOME/Library/Logs/swallowpaste-debug.log"

echo "=== Swallowpaste 调试日志分析 ==="
echo ""

# 检查应用是否在运行
if ! pgrep -f "swallowpaste" >/dev/null 2>&1; then
    echo "❌ Swallowpaste 进程不存在（可能已退出）"
    echo "   这确认了 bug：点击托盘图标后应用退出了"
    echo ""
    echo "=== 最后的日志 ==="
    tail -20 "$LOG_FILE" 2>/dev/null
    exit 1
fi

echo "✅ Swallowpaste 进程正在运行 (PID: $(pgrep -f swallowpaste | head -1))"
echo ""

echo "=== 完整日志 ==="
cat "$LOG_FILE" 2>/dev/null || echo "（日志文件不存在）"

echo ""
echo "=== 关键事件序列 ==="
grep -E 'Toggle|showAligned|ShowAt|onPanelShown|onPanelHidden|hidePanel|nsgo.Run 已返回|watchShown' "$LOG_FILE" 2>/dev/null || echo "（无关键事件）"
