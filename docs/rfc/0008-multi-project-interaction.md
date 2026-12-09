# RFC 0008：多项目交互、项目外文件与文件操作规范

- 状态：草案（2026-11-20）
- 范围：`native/plugins/{project,workspace,filetree,omnibox,search,fs}`、`mounts.json`、`session.json`
- 关联文档：[RFC 0007（三区阅读布局与双 Chat 演进）](0007-reader-layout-and-dual-chat.md) · RFC 0006（`docs/rfc-interaction` 分支）

## 1. 目标与边界

在推进三区布局（RFC 0007）和后续导读/Chat 之前，先把**多项目日常读代码时的全部交互缺口与边界条件**一次性收口：

1. 项目全生命周期管理（添加、重命名、固定、排序、同名消歧、嵌套冲突、移除）；
2. 「正在看 A 项目文件，临时翻 B 项目目录」的浏览解耦；
3. 项目外文件（`Other`）的清晰归属与一键转正；
4. 多项目下的 Omnibox、全文搜索权重分层与 `.gitignore` 过滤；
5. 文件操作（新建、改名、跨项目移动、进废纸篓）及**已打开标签/历史/锚点的路径联动**。

本 RFC 不涉及 PR 集成、LSP 或 Chat UI，全部改动聚焦在本地多项目代码阅读体验闭环。

## 2. 名词与数据模型

### 2.1 统一名词

| 名词 | 定义 |
|---|---|
| **Project** | 用户挂载的本地根目录，持久化在 `mounts.json`。 |
| **Folder** | 磁盘上的普通子目录，仅在目录树与面包屑中出现。 |
| **Other** | 不属于任何已挂载 Project 的临时文件归属分组（不是磁盘目录）。 |

### 2.2 `mounts.json` 与 `project.Mount` 扩展

在 `native/plugins/project/project.go` 现有 `Mount` 结构上补齐排序与固定语义（不再使用 `Color` 做全窗口染色，视觉主题统一走 Base46）：

```go
type Mount struct {
    ID     string `json:"id"`
    Name   string `json:"name"`   // 显示名，可独立重命名，不修改磁盘目录名
    Path   string `json:"path"`   // 规范化绝对路径（EvalSymlinks + Clean）
    Pinned bool   `json:"pinned"` // 固定后，即使没有打开文件也常驻项目列表
    Order  int    `json:"order"`  // 用户自定义顺序，从 0 递增
}
```

`project` 服务新增/补全契约方法：

- `Add(ctx, path) (Mount, MergePlan, error)`（含同名消歧与嵌套检测）
- `Remove(ctx, id) error`
- `Rename(ctx, id, displayName) error`
- `SetPinned(ctx, id, pinned) error`
- `Reorder(ctx, ids []string) error`
- `Resolve(path) (Mount, bool)`（按规范化路径前缀匹配所属项目）

## 3. 项目生命周期与边界规则

### 3.1 添加入口（统一收敛）

所有入口统一走同一套校验与落盘逻辑：

1. 顶部任务栏 / 左栏项目切换器的 `Add project…`；
2. Omnibox（`Cmd+K`）命令 `Add project…`；
3. 起始页的 `Add project…`；
4. 从 Finder 直接把目录拖进窗口左侧栏；
5. 打开项目外文件时，右/左栏顶部的 `Add as project` 一键转正。

### 3.2 同名消歧

- 默认显示名取 `filepath.Base(path)`；
- 若与已有项目重名，自动向父级追溯直到区分开，格式为 `<dir> (<parent>)`（例如同时挂载两个 `docs` 时自动命名为 `docs (attention)` 与 `docs (octogo)`）；
- 用户随时可通过项目菜单 `Rename` 改为任意显示名，不影响磁盘路径。

### 3.3 嵌套目录冲突

- **新目录是已有项目的子目录**：拒绝重复挂载，明确提示「该目录已属于项目 `<Name>`」，并自动定位/切换到该项目。
- **新目录包含一个或多个已有项目（父目录）**：弹出确认对话框「该目录包含已有项目 `A、B`，是否合并为一个项目？」；确认后移除旧子项目条目，并将其已打开文件、固定状态和历史平滑并入新父项目。
- **符号链接归一化**：校验前统一做 `filepath.EvalSymlinks` 与 `filepath.Clean`，避免软链绕过嵌套检查。

### 3.4 项目菜单与移除

项目切换器、左栏项目行右键 / `⋯` 菜单提供统一操作：

- `Rename`（仅改显示名）
- `Pin project` / `Unpin project`
- `New file` / `New folder`（在项目根创建）
- `Reveal in Finder`
- `Open in terminal`（工作目录为项目根）
- `Close all tabs`（关闭该项目下所有未固定文件）
- `Remove project`：**仅从 `mounts.json` 移除，绝不动磁盘**；该项目下已打开的文件**不强制关闭**，自动平滑降级归入 `Other`。

## 4. 「浏览项目」与「当前激活文件」解耦

解决当前「看 A 项目源码时，想翻 B 项目目录必须先强行打开 B 的某个文件」的痛点。

### 4.1 双状态模型

在工作区/左栏维护两个独立状态：

- **`ActiveProject`**：当前中区聚焦文件所属的项目（若文件在项目外则为 `Other`）；
- **`BrowsingProject`**：左栏目录树当前展示的项目。

### 4.2 联动规则

1. **默认跟随**：在中区切换已打开文件或通过 Omnibox 打开新文件时，`BrowsingProject` 自动同步到新的 `ActiveProject`，并自动展开定位到当前文件所在目录层级。
2. **手动临时切换**：点击左栏顶部项目切换器选择另一个项目 `B` 时，**只更新 `BrowsingProject = B`**，中区继续保持显示 `A` 的源码，不打断阅读；左栏顶部显示轻量提示条（如 `Browsing B · Back to A`），点击一键跳回。
3. **打开动作**：
   - 在 `B` 的目录树中单击/回车某个文件 → 中区打开该文件，`ActiveProject` 随之变为 `B`；
   - `Cmd+Click`（或右键「在右侧分屏打开」）→ 保留 `A` 的文件，中区并排打开 `B` 的文件做跨项目对照。

## 5. 项目外文件（`Other`）

任意不在已挂载项目范围内的本地文件（从 CLI、Finder 打开，或移除项目后遗留）遵循统一规则：

1. **归属**：统一归入 `Other` 分组；没有项目外打开文件时，`Other` 分组自动隐藏。
2. **目录浏览边界**：激活 `Other` 里的文件时，左栏展示该文件所在父目录的**单层起步视图**（可以向下展开子目录，**不向上越界**到 `/Users` 或 `/`）。
3. **一键转正**：左栏顶部紧贴目录名提供 `Add as project` 按钮；点击后直接将该目录挂载为正式项目（走 §3.2/§3.3 校验），该目录下所有已打开的文件自动从 `Other` 迁移归位到新项目。

## 6. 多项目下的 Omnibox、清晰分组与忽略规则

采用 Mac 启动器（Raycast / Spotlight）与 Arc 地址栏的极简策略：**不做复杂打分权重公式**，通过**固定顺序的清晰分组 + 前缀直达 + 干净的底池**保证结果 100% 可预测。

### 6.1 固定清晰分组（不混排）

唤出 Omnibox（`Cmd+K` / `Cmd+L` / `Cmd+T`）时，按固定顺序展示分组（组内仅做普通模糊匹配）：

1. **Open Tabs（最多 3 条）**：已打开标签永远最靠前，优先跳转不重复开；
2. **当前项目（组标题为当前项目名，最多 6 条）**：只列当前 `ActiveProject` 内的匹配文件；
3. **其他项目（最多 5 条）**：其余已挂载项目的文件，每行副标题标出所属项目名；
4. **Web / History** 与 **Commands**（输入 URL 时 Web 自动提至第一组）；
5. **空输入态**：展示最近文件 + 历史，便于零输入快速回跳。

### 6.2 两个极简前缀

- `>` 开头：只看 **Commands**（命令面板）；
- `@<项目名> ` 开头（支持前缀匹配）：锁定只搜指定项目内的文件，不再混入其他项目。

### 6.3 忽略规则（清洗底池）

- **目录树**：隐藏 `.git`；
- **Omnibox、快速切换与全文搜索（`project.Files`）**：默认跳过 `.git`、常见构建/缓存目录（`node_modules`、`target`、`dist`、`build`、`.venv`、`__pycache__`）以及项目根目录 `.gitignore` 命中的路径（支持目录规则、`*` 通配与 `!` 否定规则），保证大仓库下秒出结果且无噪音。

## 7. 文件操作与已打开状态联动

### 7.1 统一操作集（UI 右键菜单 + CLI 同步）

在文件树右键菜单与 `project/cli.go` 补齐并统一以下操作：

| 操作 | 规则与安全约束 |
|---|---|
| `New file` / `New folder` | 在选中目录下就地输入名称；目标已存在时报错提示，**不覆盖** |
| `Rename` | 就地改名；目标已存在时报错提示，**不覆盖**；触发路径联动事件 |
| `Move` | 支持同项目目录间拖拽、**跨项目拖拽**与 CLI 命令；目标已存在时报错提示，**不覆盖**；触发路径联动事件 |
| `Delete` | **默认移入系统废纸篓**（macOS Trash / Linux FreeDesktop Trash），不直接永久删除；CLI 的永久删除需显式确认参数 |
| `Duplicate` | 同目录复制，命名追加 ` copy`（递增防冲突） |
| `Copy path` / `Copy relative path` | 复制绝对路径或相对当前项目根的路径 |
| `Reveal in Finder` / `Open in terminal` | 在系统文件管理器中显示，或以该目录为 cwd 打开终端 |

### 7.2 路径变更与删除的状态联动（修复文件改名即断链）

新增服务事件：`project/path-moved`（载荷 `{OldPath, NewPath, IsDir}`）与 `project/path-deleted`（载荷 `{Path, IsDir}`）：

- **改名或跨项目移动时**：
  - `workspace` 匹配所有受影响的已打开标签（单文件精确匹配，目录按路径前缀批量匹配），实时更新其 `Path`、`Address` 和所属 `Project`；
  - `textdoc` 保持当前缓冲区、光标与滚动位置不丢失，不触发误报「文件不存在」；
  - 最近访问记录、固定标签以及未来 RFC 0007 的行级 `Anchor`（批注/导读）同步更新路径键。
- **移入废纸篓时**：
  - 已打开的对应标签自动关闭（或若被外部删除，按现有 `Gone` 状态温和提示，不崩溃）。

## 8. 分步实施清单

每一步独立提交，均通过 `cd native && gofmt -l . && go vet ./... && go test ./...` 及 `asl` 门禁：

1. **Step 1 · `project` 数据模型与边界校验**：扩展 `Mount`（`Pinned`/`Order`），实现 `Rename`、`SetPinned`、`Reorder`、`Resolve`、同名消歧、软链归一化与嵌套冲突检测，补齐单元测试。
2. **Step 2 · 浏览解耦与 `Other` 闭环**：在 `filetree` / `workspace` 拆分 `ActiveProject` 与 `BrowsingProject`，加顶部项目切换器与「回到当前文件」条，落地 `Other` 单层视图与 `Add as project` 一键转正。
3. **Step 3 · 多项目搜索权重与 `.gitignore`**：改造 `omnibox` 与 `project/searchengine.go`，实现当前项目优先分层排序、`@项目名` 范围过滤及 `.gitignore` 忽略匹配。
4. **Step 4 · 文件操作与路径联动事件**：补齐文件树就地新建/重命名/拖拽移动/移入废纸篓/复制，修复 `project/cli.go` 静默覆盖风险，广播 `project/path-moved` / `project/path-deleted` 并在 `workspace` 侧实时迁移已开标签。
5. **Step 5 · CLI 对齐与端到端验证**：补齐 `duplicate`、`reveal` 等 CLI 命令，跑通跨项目移动、移除项目降级到 `Other`、嵌套挂载提示的端到端测试。
