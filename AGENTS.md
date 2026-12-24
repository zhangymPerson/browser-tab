# AGENTS.md

给在本仓库里干活的 AI/自动化编码代理（以及新加入的人类）看的落地约定。
面向用户的功能说明在 `README.md`，需求与验收在 `docs/requirements.md`，
库表结构在 `docs/sqlite-schema.md`。

## 项目速览

`btab` 是一个命令行「标签页库」：粘贴一段文本 → 提取其中的链接（URL / 裸 IP /
`IP:端口`）→ 打标签入库 → 按模糊匹配检索、按使用频次排序 → 交互选中后打开或修改。
纯 Go，无 CGO，单文件 SQLite 存储。

- 语言/版本：Go（见 `go.mod`），依赖 charmbracelet（bubbletea / bubbles / lipgloss）、cobra、viper
- 入口：`cmd/btab/main.go` → `internal/cli.NewRootCmd()`
- 构建：`just`（格式化 + 测试 + 构建，构建元信息通过 `-ldflags` 注入）

## 常用命令

```bash
just                # format → test → build（提交前必须绿）
just format         # gofmt -w . && go mod tidy
just vet            # go vet ./...
just test           # go test ./... -count=1 -timeout 300s
just build          # → bin/btab（带 version/commit/构建时间）
just run -- --help  # 本地跑

go test ./internal/cli -run TestAlter -v   # 单个用例
```

提交前的最低验证：`just`（或至少 `gofmt -l .` 无输出 + `go vet ./...` +
`go test ./... -count=1 -timeout 300s` 全绿）。涉及 TUI/交互的改动**不要硬啃
自动化**，跑完能自动化的部分后，把命令交回给用户在自己的终端里手验
（管道、`script`、CI 都测不出渲染问题，还容易把会话卡住）。

## 目录与职责

| 包 | 职责 |
| --- | --- |
| `internal/cli` | cobra 命令，只做编排：读配置 → 开库 → 调 store/llm/tui → 打印 |
| `internal/store` | 唯一的 SQL 入口（`database/sql`），迁移在 `migrations.go` |
| `internal/model` | 纯数据结构（`Link`、`LinkWithTags` 等），不含逻辑 |
| `internal/extract` | 离线正则提取 + URL 归一化（`NormalizeLoose`） |
| `internal/llm` | OpenAI 兼容客户端（`ExtractLinks` / `AnalyzeLink` / `EditLink` / `ParseMeta`） |
| `internal/tui` | 只收输入、只返回选择，不含业务逻辑 |
| `internal/bookmark` | 各浏览器书签文件定位与解析 |
| `internal/config` | viper 配置加载（`BTAB_*` 环境变量覆盖文件） |
| `scripts/` | 安装脚本（mac/linux/windows） |

分层是**单向**的：`cli → {store, llm, tui, extract, bookmark, model}`，
`store/llm/tui` 不反向依赖 `cli`，也不要让 `tui` 碰数据库。

## 硬性规则（改代码前先读）

### 面向用户的输出
- 用户可见文案一律**中文**；代码注释、标识符、commit message 用**英文**。
- 表格类输出**每条记录只占一行**：统一走 `internal/cli/table.go` 的
  `writeTable`（按 `ansi.StringWidth` 手写 padding，CJK 才对齐；URL 列按权重
  分配宽度并以 `…` 截断）。
- 宽度为 0（管道 / 文件 / `--json`）时**不得截断**：`btab list | grep` 必须
  能拿到完整值。
- 状态信息走哪个流是约定：`add` 的解析报告走 **stdout**（用户要看），
  `extract` 的诊断走 **stderr**（保证 `--json` 的 stdout 干净）。新增命令时
  沿用：结构化输出 stdout，进度/告警 stderr。

### LLM 是可选增强
- 没配 `llm_api_key`、`--no-llm`、网络/鉴权/解析失败 → **一律降级**，主流程
  不能中断；降级时必须**打印真实原因**（`LLM 不可用（%v），已用正则模式`）。
- 排查用 `btab llm test [文本]`，它会打印 endpoint / model / 打码的 key 和上游
  真实报错。
- 请求统一走 `internal/llm` 的 `chat()`：它负责解包
  `choices[0].message.content`、限制 body 大小、把 HTTP 状态码和响应片段带进
  错误。不要在 CLI 层自己发 HTTP。

### 数据与迁移
- schema 变更只能在 `internal/store/migrations.go` **追加**新的
  `migrationNNNN` 并递增 `meta.schema_version`；**不要修改已发布的迁移**，
  升级路径靠 `migrate()` 增量执行（当前 v3）。
- 标签有两层信息：`link_tags.source`（`manual` | `ai`）决定「谁能删它」——
  AI 只能刷新 source=`ai` 的标签，手工标签永不被自动流程删除；
  `links.ai_analyzed_at` 才是「这条已经被 LLM 分析过」的标记（因为模型可能
  复述手工标签名，只看标签来源会判断错）。
- `import` 是**幂等**的：`UpsertImported` 就地更新标题，**不**增加
  `seen_count`（导入不等于访问）；`--reanalyze` 才强制重新分析。
- 时间字段由 SQLite `datetime('now')` 生成（UTC，`YYYY-MM-DD HH:MM:SS`），
  展示层如需本地时间再转换；`updated_at` 由触发器维护，不要手写。

### 交互与可测试性
- 任何需要交互的行为都必须有非交互出口（flag / id 参数），否则脚本和测试都
  没法用。
- 交互入口在 `internal/cli` 里以**包级变量**暴露，测试直接替换：
  `openURL`、`promptLine`、`promptValue`、`pickLink`、`isInteractive`。
  新增交互点时沿用这个模式，不要直接调 `tui.*`。
- TTY 判断统一用 `tui.IsInteractive()`（stdin 是否终端），不要自己造。

### 执行任何命令都必须带超时（血泪教训）
真有这么一次：为了验证 `btab alter` 的交互路径，用 `script` 起了个半开终端，
它一直等 stdin，于是整条命令挂了 **33 分钟**才发现。血的规定：

- **每条** `go test` / 构建 / 脚本 / 一次性验证命令都要显式限时。
  `go test` 自带 `-timeout`，默认 10m 太长，统一写短一点：
  `go test ./... -count=1 -timeout 300s`；单个用例 `-run X -timeout 60s`。
- 在 agent 工具层同时设超时（如 bash 工具的 `timeout` 参数、
  `$env.NU_MCP_PROMOTE_AFTER`），保证「卡住会被杀掉」，而不是无限等。
  宁可超时失败重跑，也不要静默阻塞。
- 非交互命令一律**关掉 stdin**：`cmd < /dev/null`，避免某处读输入把进程挂住。
- 起后台进程必须成对收尾：`cmd & pid=$!; …; kill $pid`，不留孤儿；能用
  `httptest` 或一次性前台命令就别起后台服务。
- macOS 没有 GNU `timeout`：用 `gtimeout`（coreutils），或
  `perl -e 'alarm 30; exec @ARGV' cmd args…`。
- 需要真实终端才能验证的东西（TUI 渲染、模糊选择器、`btab alter` 的交互分支、
  真浏览器书签读取），**跑完自动化部分就提醒用户自己跑**，并给出可直接复制的
  命令 + 预期输出；不要为了「验证」去反复折腾 pty / `script` / 真 TTY。

### 测试
- 必须在时限内跑完、**不读 stdin**、**无副作用、无网络**：`internal/cli`
  的 `TestMain` 已把 `BTAB_CONFIG` / `BTAB_DB` 指向临时目录（否则开发者本机
  的真实配置会漏进测试、偷偷发请求）；单个用例需要干净环境时用
  `clearBTABEnv(t)`。
- LLM 用 `httptest`：`llmServer(t, status, body)` / `metaServer(...)` /
  `envelope(t, content)`。
- 断言用标准库 `testing`，不引入断言库；新增行为要带**失败用例**（降级、
  非法输入、上游报错）。
- 交互流程用 `stubAlter(t, answers...)` 这类脚本化桩驱动，**不要在测试里起
  真 TUI**（既测不出渲染，又能把测试挂死）。
- 不是所有功能都值得自动化：核心逻辑（提取、排序、store、LLM 降级、alter 的
  状态变更）必须有测试；纯渲染/真终端交互手工验即可，别为此堆脆弱用例。

### 构建元信息
- `Version` / `BuildCommit` / `BuildTime` 只由 `justfile` 的 `-ldflags` 注入，
  代码里不要写死；构建时间是构建机**本地时区**，格式 `YYYY-MM-DD hh:mm:ss`。

## 提交与文档

- 分支名形如 `YYYY-MM-DD-<主题>`（例：`2026-12-23-browser-tab-m3-m5`）。
- commit message 用英文，**一段一句话标题 + 按模块列要点**，说明「为什么」而不
  是复述 diff（参考 `git log`）。
- 改动牵涉到用户可见行为时同步更新文档：`README.md`（用法/示例）、
  `docs/requirements.md`（需求条目）、`docs/sqlite-schema.md`（表结构变更）。
