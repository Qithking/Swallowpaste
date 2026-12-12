# Swallowpaste

macOS 剪贴板历史管理工具，基于 [NSGo](https://nsgo.dev) 框架构建，交互模型参照 [Maccy](https://github.com/p0deje/Maccy)。

## 功能特性

- **菜单栏常驻**：托盘图标点击开关面板，支持全局快捷键（默认 ⇧⌘C，可自定义）
- **实时搜索**：精确 / 大小写不敏感 / 正则 / 模糊匹配四种方式过滤历史
- **多类型条目**：文本、图片（PNG/TIFF 统一转 PNG 存储）、文件（含 Finder 多文件复制）
- **键盘优先**：↑↓ 导航、Enter 复制、⌘1–9 快捷选择、置顶条目可分配 ⌥字母 键
- **预览侧栏**：悬停条目向左展开 300 宽预览面板，文件条目显示 Quick Look 缩略图
- **点击直接复制**：单击列表行即复制该条目；再次 ⌘V 粘贴到目标应用（可选自动粘贴到原应用，需辅助功能权限）
- **持久化存储**：SQLite 历史库，重启不丢失；置顶条目优先展示
- **原生外观**：半透明毛玻璃面板，失焦自动隐藏，支持拖动把手调整面板最大高度

## 目录结构与文件用途

```
Swallowpaste/
├── app.go                    # 程序入口 main：装配托盘、全局快捷键、面板窗口、启动剪贴板轮询器
├── nsgo.yaml                 # NSGo 应用配置：应用名、bundle id、版本号、应用图标
├── release.sh                # 发布脚本：构建 universal 产物并统一打包为一个 dmg
├── assets/                   # 应用图标（icns/png）与托盘图标（明暗两套）素材
├── docs/
│   └── Maccy_UI交互文档.md    # UI 交互规范（开发参照，各轮改动均对齐此文档）
├── packaging/
│   └── macos/                # macOS 打包资源（Info.plist 等）
├── dist/                     # 构建与发布产物输出目录
└── internal/                 # 全部业务代码（Go internal 包，外部不可引用）
    ├── clipboard/            # 【剪贴板轮询器】监听系统剪贴板变化并入库
    │   ├── clipboard.go      #   轮询主循环：ClipboardChangeCount 序列号门控（内容未变不读数据）、
    │   │                     #   内容哈希判重、条目构造（预览截断/大小上限）、四种搜索过滤实现
    │   ├── file.go           #   文件条目识别：file:// 文本与 Finder 的 public.file-url 表示、
    │   │                     #   多文件复制（每个剪贴板 item 一个 file-url）、URL 解码本地路径
    │   └── image.go          #   图片条目提取：PNG 直取 / TIFF 转 PNG、超大图降采样、
    │                         #   透明 PNG 打白底、PNG 优先于 TIFF
    ├── history/              # 【历史存储】
    │   └── history.go        #   SQLite 历史库：记录去重（同内容刷新时间戳）、置顶（pin）、
    │                         #   删除/清空（保留置顶）、超额裁剪（置顶不裁）、
    │                         #   列表元数据与图片二进制分离存取（大字段不进列表查询）
    ├── settings/             # 【用户偏好】
    │   └── settings.go       #   YAML 持久化（应用支持目录）：默认值、保存/加载、
    │                         #   配置缺失或损坏时回退默认
    ├── paste/                # 【自动粘贴】
    │   └── paste.go          #   复制后把内容粘贴回之前聚焦的应用：osascript 发送 ⌘V，
    │                         #   需要用户授予辅助功能权限
    ├── appicon/              # 【来源应用图标】
    │   └── appicon.go        #   按 bundle id 解析应用图标为 PNG：磁盘缓存 → 本地应用目录
    │                         #   扫描 → LaunchServices（osascript）→ icns 提取 → sips 转换
    ├── filepreview/          # 【文件缩略图】
    │   └── filepreview.go    #   文件条目预览图：qlmanage（Quick Look）生成 64px 缩略图，
    │                         #   落盘缓存；无法生成返回 nil（UI 回退类型图标）
    └── ui/                   # 【界面层】全部用户可见界面
        ├── popup.go          #   主面板：搜索框、历史列表行构建（文本/文件/图片三种行模板、
        │                     #   hover 蓝背景、单击复制）、预览侧栏、页脚、底部拖动把手
        │                     #   （30ms 节流调整最大高度）、显示/隐藏与状态重置
        ├── tray.go           #   托盘菜单：打开面板/暂停轮询/关于/退出等菜单项与暂停状态管理
        ├── windows.go        #   附属窗口：「关于」+「偏好设置」（General/Appearance/
        │                     #   Storage/Ignore/Advanced 五标签页，含忽略应用/类型/正则）
        ├── editor.go         #   条目编辑器：Sheet 模态表单，编辑标题、内容与置顶快捷键字母
        └── image_cache.go    #   图片二进制 LRU 缓存（上限 24 张）：列表条目只存宽高元数据，
                              #   图片按需加载缓存；面板隐藏时整体清空释放内存
```

每个源文件均有对应的 `_test.go` 测试（单元测试 + 基于 nsgotest 模拟引擎的响应式 UI 回归测试）。

## 数据流

```
系统剪贴板 → clipboard 轮询器（序列号门控 + 哈希判重）
          → history 历史库（SQLite，图片/文件元数据分离）
          → ui 主面板（列表行渲染 ← appicon 来源图标 / filepreview 缩略图 / image_cache）
          → 用户点击 → WriteClipboardItems 写回剪贴板 →（可选）paste 自动粘贴
```

## 开发

```bash
# 安装 nsgo CLI
curl -fsSL https://nsgo.dev/install.sh | sh

# 开发模式运行（热重载）
nsgo dev

# 运行全部测试（含竞态检测）
go test ./... -race

# 构建 macOS 应用
nsgo build

# 构建并发布 dmg
./release.sh
```

## License

MIT
