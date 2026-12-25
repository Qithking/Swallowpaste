# Swallowpaste

![Latest Release](https://img.shields.io/github/v/release/Qithking/Swallowpaste?include_prereleases)
![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey)
![License](https://img.shields.io/github/license/Qithking/Swallowpaste)

> PC 全端（macOS / Windows / Linux）剪贴板历史管理工具，基于 [NSGo](https://nsgo.dev) 框架构建，交互模型参照 [Maccy](https://github.com/p0deje/Maccy)。

## 目录

- [功能特性](#功能特性)
- [下载安装](#下载安装)
- [快捷键](#快捷键)
- [鼠标操作](#鼠标操作)
- [开发与构建](#开发与构建)
- [项目结构](#项目结构)
- [数据流](#数据流)
- [安全](#安全)
- [License](#license)

## 功能特性

- **菜单栏 / 系统托盘常驻**：图标点击开关面板，全局快捷键默认 ⇧⌘C / Ctrl+Shift+C，可在偏好设置中录制自定义
- **实时搜索**：子串（大小写不敏感）/ 模糊 / 正则 / 混合（依次尝试）四种过滤模式；⌃U 清空、⌃H 删末字符、⌃W 删末单词
- **多类型条目**：文本、图片（PNG/TIFF 统一转 PNG 存储，超大图自动降采样）、文件（含多文件复制与「文本+文件」混合条目）
- **多选批量操作**：⌘/Ctrl+单击点选、⇧+单击或 ⇧↑/⇧↓ 连选；选中后右键批量「复制并拼接 N 条 / 置顶 N 条 / 删除 N 条」，拼接结果作为新条目入库并写回剪贴板
- **序列粘贴队列**：开启后 ⇧Enter 或右键把条目加入队列，触发键（默认 ⇧⌘V / Ctrl+Shift+V）逐条取出粘贴；页脚显示剩余条数徽标，可一键清空
- **键盘优先**：↑↓/⌃N/⌃J/⌃P 导航、Enter 复制、⌘1–9 / Ctrl+1–9 快捷选择前 9 项、⌘A–Z / Ctrl+A–Z 选中已分配字母的置顶条目
- **预览侧栏**：悬停或键盘高亮停留自动展开（默认延迟 1.5s，可调），鼠标横向推动行也可展开；显示图片大图 / 文件全路径 / 全文内容；⌃Space 手动开关
- **来源应用图标**：条目行首显示复制来源应用图标（macOS 按 bundle id 定位 + icns 提取，Windows 从 exe 资源提取，Linux 解析 .desktop 与 hicolor 图标）
- **单击即复制**：单击列表行即复制该条目并关闭面板；三平台均支持可选自动粘贴回原应用（macOS 需辅助功能权限）
- **隐私防护**：忽略来源应用 / 忽略剪贴板类型 / 忽略正则三类规则；敏感数据防护可识别密码、密钥、验证码等内容，按「丢弃」或「打码展示」处置（预置常见密码管理器来源名单）
- **加密存储**：SQLite 历史库条目内容全量 AES-256-GCM 加密，密钥机器绑定；重启不丢失，列表元数据与图片二进制分离存取
- **外观设置**：深色 / 浅色 / 跟随系统主题；面板透明度 0.30–1.00 可调（默认 0.35）、图片缩略图高度、菜单图标样式（应用 / 剪贴板 / 剪刀）可配置；半透明毛玻璃面板，失焦自动隐藏
- **存储管理**：历史上限（默认 100 条）与排序方式（最近复制 / 最早复制 / 复制次数）可配；退出时可按保留天数自动清理旧条目，亦可同时清空系统剪贴板
- **登录自启**：可开启开机登录自动运行（macOS SMAppService / Windows 注册表 Run 键 / Linux XDG autostart），并与系统真实状态双向同步
- **应用内更新**：稳定版 / 测试版轨道与 GitHub 直连 / 代理下载通道可选；下载 SHA-256 校验，三平台各自静默安装重启（自动检查可关闭）

## 下载安装

前往 [Releases](https://github.com/Qithking/Swallowpaste/releases) 按平台下载：

| 平台 | 资产 | 安装方式 |
| --- | --- | --- |
| macOS | `swallowpaste-<版本>-macos-universal.dmg` | 打开 dmg 拖入「应用程序」（universal 双架构，arm64 + Intel） |
| Windows | `swallowpaste-<版本>-windows-x64/arm64-setup.exe` | NSIS 标准向导安装（附 sha256 校验文件）；安装时自动关闭运行中的程序 |
| Linux | `swallowpaste-<版本>-linux_x64/arm64.zip` | 解压得到裸二进制目录（含 .desktop 与图标），按桌面环境自行集成 |

安装后可在「关于」窗口或设置内检查更新；开启「自动检查更新」时，每次打开主界面会静默检查（发现新版本才提示）。

## 快捷键

macOS 使用 ⌘/⌥，Windows/Linux 对应 Ctrl/Alt。

**全局（任意应用前台生效）**

| 动作 | 快捷键 |
| --- | --- |
| 开关主面板 | ⇧⌘C / Ctrl+Shift+C（默认，可在偏好设置中录制自定义） |
| 序列粘贴·取出下一条 | ⇧⌘V / Ctrl+Shift+V（默认，开启「序列粘贴模式」后生效；队列为空时唤起面板收集） |

**面板内·导航**

| 动作 | 快捷键 |
| --- | --- |
| 上 / 下移动高亮 | ↑ / ↓（⌃P / ⌃N 同效，⇧↑ / ⇧↓ 连选） |
| 跳到第一条 / 最后一条 | Home / End（⌘↑ / ⌥↑、⌘↓ / ⌥↓ 同效） |
| 翻页 | PageUp / PageDown |
| 隐藏面板 | Esc（点击面板外或菜单图标同样生效） |

**面板内·选择与操作**

| 动作 | 快捷键 |
| --- | --- |
| 复制高亮条目 | Enter（是否自动粘贴由偏好设置决定） |
| 快捷复制第 n 条 | ⌘1–9 / Ctrl+1–9 |
| 复制置顶条目 | ⌘A–Z / Ctrl+A–Z（匹配条目分配的字母） |
| 置顶 / 取消置顶 | ⌥P / Alt+P（默认，可自定义） |
| 删除高亮条目 | ⌥⌫ / Alt+Backspace（默认，可自定义）；非编辑态裸 ⌫ 同效 |
| 切换预览侧栏 | ⌃Space（默认，可自定义） |
| 清除未置顶条目 | ⌘⌥⌫ / Ctrl+Alt+Backspace |
| 全部清除 | ⌘⌥⇧⌫ / Ctrl+Alt+Shift+Backspace |
| 打开偏好设置 | ⌘, / Ctrl+, |
| 退出 | ⌘Q / Ctrl+Q |

> Enter / 单击按住修饰键的组合动作由「自动粘贴」「粘贴无格式」两个开关共同决定（详见交互文档 §10）；⇧Enter 在序列粘贴模式开启时为「加入队列」。

## 鼠标操作

- **单击行**：复制该条目并关闭面板
- **⌘/Ctrl+单击**：点选 / 取消单条（可跨行累积多选）
- **⇧+单击**：以锚点为起点到目标行连续连选
- **右键行**：上下文菜单——复制 / 置顶（切换）/ 加入序列队列（开启序列粘贴时）/ 在文件管理器中显示（文件条目）/ 忽略来源应用 / 删除；已多选时变为批量菜单——复制并拼接 N 条 / 置顶 N 条 / 删除 N 条
- **拖动面板底部把手**：调整面板最大高度（记忆保存，按展开方向自适应上下拉伸）

## 开发与构建

环境要求：Go（版本以 [go.mod](go.mod) 为准）+ nsgo CLI v0.7.0（CI 固定版本，与 go.mod 的 nsgo 库版本同源）。

```bash
# 安装 nsgo CLI
go install github.com/nsgo-dev/nsgo/cmd/nsgo@v0.7.0

# 开发模式运行（热重载）
nsgo dev

# 静态检查与全量测试（含竞态检测）
go vet ./...
go test ./... -race

# 构建当前平台应用（默认 macos_arm64）
nsgo build

# 构建其他平台（CI 同款命令）
nsgo build -target macos_universal                              # macOS universal dmg
nsgo build -skip-installers windows -target windows_x64,windows_arm64   # Windows 产物（NSIS 向导另打包）
nsgo build -skip-installers linux -target linux_x64,linux_arm64          # Linux 裸二进制目录

# 发布：交互菜单（发版 / 构建 universal dmg / 本地构建 Windows 安装器等）
./release.sh
```

推送 `v*` tag 触发 GitHub Actions 三平台构建并发布 Release（见 `.github/workflows/release.yml`）。核心包配套单元测试与基于 nsgotest 模拟引擎的响应式 UI 回归测试，`go test ./... -race` 全量通过。

## 项目结构

```
Swallowpaste/
├── app.go / app_test.go      # 程序入口 main：装配托盘、全局快捷键、面板窗口、开机自启、启动剪贴板采集
├── nsgo.yaml                 # NSGo 应用配置：bundle id、版本号、应用图标、构建目标
├── go.mod                    # Go 模块与依赖（nsgo v0.7.0、modernc.org/sqlite 等）
├── release.sh                # 发布脚本：交互菜单（提交推送 / 发版 / 构建 dmg / 本地 Windows 安装器等）
├── assets/                   # 应用图标（icns/png/ico）与托盘图标（明暗两套）素材
├── docs/                     # UI 交互规范（Maccy_UI交互文档.md）与工程文档（_工程现状 / _待办与改进路线）
├── packaging/                # 打包资源：macos/（Info.plist 等）、windows-setup.nsi（NSIS 向导安装器）
├── .github/workflows/        # release.yml：tag 触发三平台构建发布
├── dist/                     # 构建与发布产物输出目录
└── internal/                 # 全部业务代码（Go internal 包，外部不可引用）
    ├── clipboard/            # 【剪贴板采集】事件驱动优先（Win WM_CLIPBOARDUPDATE / Linux XFixes+Wayland），失败回退轮询；
    │                         #   序列号门控判重、前台应用快照、文本/文件/图片提取归一化、忽略链、敏感判定
    ├── history/              # 【历史存储】SQLite：去重、置顶、删除/清空、超额裁剪、元数据与图片二进制分离；
    │                         #   AES-256-GCM 加密与明文迁移、机器绑定密钥（Keychain/凭据管理器）
    ├── settings/             # 【用户偏好】YAML 持久化（原子写入，坏文件备份）
    ├── paste/                # 【自动粘贴】三平台：macOS osascript / Windows keybd_event / Linux xdotool
    ├── updater/              # 【应用内更新】检查 Releases（stable/beta 轨道）→ SHA-256 校验下载 → 各平台静默安装重启
    ├── appicon/              # 【来源应用图标】三平台解析为 PNG 并落盘缓存
    ├── lru/ logpath/         # 通用 LRU 容器；日志路径（DEBUG 构建）
    └── ui/                   # 【界面层】popup/panel/keys/rows/preview/prefs/about/update_dialog/tray/menuicon/reveal…
```

## 数据流

```
系统剪贴板 → clipboard 采集（事件驱动优先，回退轮询；序列号门控 + 前台应用快照 + 哈希判重）
          → 忽略链（暂停 / 仅忽略下次 / 忽略来源 / 忽略类型 / 忽略正则 / 敏感防护）
          → history 历史库（SQLite，AES-256-GCM 加密，图片/文件元数据分离）
          → ui 主面板（列表行渲染 ← appicon 来源图标 / image_cache 按需加载）
          → 用户选中 → 写回剪贴板（批量 = 换行拼接成新条目）→（可选）三平台自动粘贴

关于窗口 / 设置 → updater 检查新版本（stable/beta 轨道）→ SHA-256 校验下载 → 平台安装器 → 安装重启
```

## 安全

- **存储加密**：历史条目内容 AES-256-GCM 加密（随机 nonce，机密性 + 完整性），hash / 时间戳 / 置顶等元数据明文以支撑检索；密钥经 HKDF 从机器标识派生并绑定本机，系统钥匙串不可用时降级为内存库（不落盘明文）
- **注入防护**：SQL 全参数化；外部命令均为 argv 数组调用不经 shell；压缩包解压校验路径防 zip-slip
- **更新完整性**：下载边流式计算 SHA-256 并与同名 `.sha256` 比对，不匹配硬阻断
- **敏感数据防护**：默认关闭，启用后「丢弃」优先于「打码」；内置规则覆盖长数字串、Hex 密钥、Base64、关键词与 OTP，误报已收紧（放行日期 / 手机号等）

## License

AGPL-3.0（见 [LICENSE](LICENSE)）
