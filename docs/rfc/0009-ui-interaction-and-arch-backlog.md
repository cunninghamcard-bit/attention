# RFC 0009：UI 组件升级、缺失交互补齐与架构优化总清单

- 状态：批一～批三核心项已全部落地 `integ/reader-v1`（`@5adab43`，2026-11-21）
- 关联文档：[RFC 0007（三区阅读与双 Chat 演进）](0007-reader-layout-and-dual-chat.md) · [RFC 0008（多项目交互规范）](0008-multi-project-interaction.md)
- 说明：汇总对比 TS 版 Obsidian、本地 `acard-ui` 组件库与 `native/` 现状后的全部待完成项，按优先级分四批推进。

## 批一：收口当前分支与立刻拉升视觉质感（最高优先级）

### 1.1 `feat/multi-project-model` 收尾
- [x] `textui` 接入 `Cmd+S`（`editor:save`）立即落盘与标签关闭前 `l.Close` 刷盘（`99c7d10`）
- [x] 补齐 `native/internal/textdoc/textdoc_test.go` 自动保存与写回抑制单测（`99c7d10`）
- [x] 编译本地 `attention` 二进制并实测多项目切换、Omnibox 分组与无感自动保存手感（`/tmp/attention-reader-v1`）

### 1.2 收口 `integ/trial` 已验证的 UI 与体验分支
- [x] 合入 `feat/base46-themes`（98 套成熟配色 + 界面与编辑器统一主题）
- [x] 合入 `feat/content-borders`（去除割裂边框、统一表面层次）
- [x] 合入 `feat/reading-rail`（右侧大纲与阅读进度条）
- [x] 合入 `feat/tab-close-undo`（关闭标签撤回 Toast）
- [x] 合入 `feat/folder-page`（目录与项目概览页）

### 1.3 全面接入 `acard-ui` 组件库，清退 `native/ui` 手写重复件
- [x] 升级 `native/go.mod` 中的 `acard-ui` 依赖到最新可用版本
- [x] 清退 `native/ui` 中与 `acard-ui` 重复的手写基础控件：`Dialog` → `dialog`、`IconMenu` → `contextmenu`/`menu`、`SearchField` → `searchfield`、`NumberField` → `numberfield`（`3aa2acb`、`c3eadb1`，已删除 `native/ui/input.go` 与 `native/ui/overlay.go`）
- [x] 接入核心质感组件：
  - `breadcrumb`（顶部路径面包屑与目录弹出切换）
  - `emptystate` + `skeleton`（替换空白页与面板 `Loading…` 文本，`3aa2acb`、`c3eadb1`）
  - `toast` / `toaststack` / `undotoast`（全局通知反馈层 `plugins/notice`，`425c4b3`）
  - `kbd` + `shortcutrecorder`（快捷键徽章与热键设置可视化录制，`3aa2acb`、`53e1c42`）
  - `hovercard`（悬停预览容器，`cbb5088`）
  - `tocprogress`（文档/代码大纲进度联动）
  - `inlineedit` / 行内编辑（文件树就地新建与重命名，`64a500b`）
- [ ] 可选视觉微调：`Disclosure` 折叠箭头与 `resizablepanels`/`splitbar` 拖拽手感细化

## 批二：补齐核心代码阅读器交互（对齐 TS 版高价值体验）

- [x] **全局 Notice / Toast 服务**：提供统一通知插件 `plugins/notice`，承接保存、文件操作与撤回反馈（`425c4b3`）
- [x] **文件树完整右键菜单与就地操作（RFC 0008 Step 4）**：
  - [x] 就地 `New file` / `New folder` / `Rename`（防重名静默覆盖，`64a500b`）
  - [x] `Duplicate` + `Copy path` / `Copy absolute path` + `Reveal in Finder` + `Open in terminal`（`0d86588`、`64a500b`）
  - [x] 删除默认移入系统废纸篓（macOS / Linux Trash，`4b39bc1`）
  - [x] 广播 `project/path-moved` / `project/path-deleted`，`workspace` 实时迁移已打开标签与路径，不断链（`4b39bc1`）
  - [ ] 拖拽移动（同项目与跨项目，待需要时补齐）
- [x] **代码文件大纲（无 LSP 轻量版）**：扩展 `plugins/outline`，支持 Go (AST) / Rust / Python / TS-JS 符号结构提取（`8de83a8`）
- [x] **悬停预览（`PagePreview`）**：利用 `acard-ui/hovercard` 在 `plugins/backlinks` 实现悬停预览文件片段（`cbb5088`）
- [x] **编辑器状态栏快捷切换**：支持快速查看与切换 TabSize、自动换行、语言模式（`54a7e64`）
- [x] **热键设置可视化录制**：用 `shortcutrecorder` 重做热键设置页，支持录制、冲突提示与自动解绑（`53e1c42`）

## 批三：核心架构优化（消除性能与耦合瓶颈）

- [x] **内存文件清单增量缓存（解决大仓库卡顿）**：
  - [x] `plugins/project` 改为监听 `fs/changed` 增量维护内存文件表（`c986823`）
  - [x] `switcher`、`omnibox` 直读内存缓存，消除每次打开 `Cmd+K` 现场 `WalkDir` 的延迟（`c986823`）
  - [x] 补齐 2 万文件规模的缓存读取与增量更新单测和基准测试（`5adab43`）
- [x] **拆分 `workspace` 上帝对象**：
  - [x] 将导航路由与布局历史撤销/重做栈拆出为 `internal/navhistory` 与 `workspace/navigation.go`（`07128cb`）
- [ ] **仓库与工程收敛**：
  - 待 Go 原生版日常主力稳定后，按 `roadmap.md` P5 清理旧 Electron/TS 双轨与冗余配置

## 批四：新时代差异化演进（待底座稳固后依次推进）

- [ ] **外部 Agent 导读流（Trail Protocol）**：CLI `trail:create`/`trail:push` + 键盘 Triage（`J/K`、`H/L`）
- [ ] **区间锚点装饰 + 双 Chat 系统**：左栏主干 Chat（全局方向）+ 右栏细节 Chat（选区即分叉、按文件自动切换）+ 一键回流主干（Promote）
- [ ] **PR 审查插件（后置独立插件）**：`pr://` 资源直接复用三区骨架与锚点契约
