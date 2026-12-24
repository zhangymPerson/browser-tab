# browser-tab 需求文档

- 版本：v0.1（草案）
- 日期：2026-12-23
- 状态：待评审（文中「待确认」项需要使用者拍板）
- 技术栈：Go 1.27+ / SQLite / CLI

---

## 1. 背景与目标

### 1.1 背景

日常浏览、聊天、看文档时经常随手复制一段内容，里面混着若干链接（URL、裸 IP、IP:端口）。
手动整理这些链接费时费力：要么丢进笔记再也不看，要么散落在各种地方找不到。
需要一个工具：**粘贴内容 → 自动提取链接 → 存入本地库 → 随时检索、打开**，并且检索时**越常用的链接越靠前**。

### 1.2 目标

提供一个单二进制、离线优先的 Go CLI 工具（暂定名 `btab`），实现：

1. 从粘贴文本中自动提取链接，支持 `http://` `https://` `ftp://` 等常见 scheme，以及**裸 IPv4**、**IP:端口**格式。
2. 两种提取方式：
   - **离线正则规则**：确定性、快、无网络依赖，作为默认和兜底；
   - **LLM 大模型提取**：配置了 LLM 信息时启用，能提取正则漏掉的链接（如无 scheme 的 `example.com/path`），并顺带生成标题与标签。
3. **随时检索**：按 URL / 标题 / 标签 / 域名模糊搜索。
4. **自动打标签**：有 LLM 时自动为每条链接生成标签，也支持手动增删标签。
5. 使用 **SQLite** 本地存储，数据归用户所有。
6. **使用频次加权**：检索次数越高的链接，在检索结果中越靠前。
7. **导入浏览器书签**：一键导入 Chrome / Firefox / Safari / Edge 书签，与粘贴提取的链接合并入库（见 FR-9）。

### 1.3 非目标（v1 明确不做）

- 不读取浏览器历史、不做浏览器扩展、不做与浏览器的双向同步（书签**导入**属于 v1 范围，见 FR-9）。
- 不做浏览器扩展。
- 不做多用户 / 账号 / 云端同步。
- 不搞「全功能 TUI 管理界面」：交互式 TUI 只用于**输入与选择**两个增强点（见 FR-11），纯命令行保持完整、可脚本化（`--json` 等），管道/脚本环境下自动禁用 TUI。
- 不做通用网络爬虫 / 网页标题在线抓取（仅依赖粘贴内容本身；LLM 模式也不主动联网抓页面）。

### 1.4 反目标（做了就算失败）

- 提取结果里夹带明显非链接的噪声（例如把正文里的普通 IP 误当成链接而拒绝纠错）。
- 依赖网络才能完成核心流程（离线必须可用）。
- 数据存私有格式、无法导出，用户一旦想迁移就被锁死。
- 链接重复堆积、无法去重。

---

## 2. 使用场景（用户故事）

| 编号 | 场景 | 期望行为 |
|---|---|---|
| US-1 | 我在聊天/文章里复制了一段含 3 个链接的文本，运行 `btab add "…"` | 3 个链接被提取、去重后入库，打印入库摘要（含标题/标签，若有 LLM） |
| US-2 | 文本里有 `192.168.1.1`、`10.0.0.5:8080` | 裸 IP 与 IP:端口也被识别为链接并入库 |
| US-3 | 没配 LLM 时重复 US-1 | 仅用正则提取，仍能正常入库，无报错 |
| US-4 | 我搜索 `btab search nginx 日志` | 返回标题/URL/标签命中的链接，`nginx` 相关、且我点开最多的排最前 |
| US-5 | 我打开某链接 `btab open 12` | 默认浏览器打开该 URL，其频次 +1，下次检索更靠前 |
| US-6 | 同一链接被第二次粘贴 | 不产生重复记录，仅更新最近出现时间与 seen 计数 |
| US-7 | 我想给链接加标签 `btab tag 12 add 运维` | 标签写入并参与检索；LLM 已自动打的标签可手动修正 |
| US-8 | 我配了 LLM（DeepSeek / OpenAI / Ollama 任一种兼容端点）再 add | 自动提取标题、生成标签，失败时自动降级为正则结果并提示 |
| US-9 | 我想看库里有多少链接、哪些最常用 | `btab stats` 给出总数、标签数、Top 高频链接 |
| US-10 | 我换了浏览器/想迁移旧书签 | `btab import chrome` 自动探测 Chrome 书签文件，批量入库并与已有链接去重 |
| US-11 | 我想在终端里直接粘贴一段长文本入库 | `btab add` 进入类似 `gum write` 的编辑器粘贴内容；`btab add --input` 类似 `gum input` 单行输入 |
| US-12 | 检索结果多、不想敲完整关键字 | `btab search`（无参数）进入模糊选择器：输入即过滤、方向键选择、回车打开 | 

---

## 3. 功能需求

优先级：P0 = v1 必须；P1 = v1 应有、缺了也可先发布；P2 = 后续增强。

### FR-1 链接提取（P0）

- 输入来源：命令行参数文本，或 `-` 从 stdin 读取（便于 `pbcopy`/管道粘贴）。
- 支持格式：
  - 带 scheme：`http://` `https://` `ftp://`，并扩展支持 `ftps://` `sftp://` `ssh://` `file://` `ws://` `wss://`（scheme 白名单可配置）。
  - 裸 IPv4：`\b(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}\b`，逐段校验 0–255。
  - IP:端口：上述 IPv4 后跟 `:端口`（1–65535）。
  - （P1）无 scheme 的域名形态 `www.example.com/path`：正则易误报，默认不提取，交给 LLM；可经配置开启实验性规则。
- 后处理：去首尾空白与常见成对标点（`' " <> ［ ］（） ；：` 等）；URL 内部保留 `?query` 与 `#fragment`。
- 同一次输入内的重复 URL 只保留一条。
- 提供 `btab extract` 干跑命令：只打印提取结果、不写库，便于调试规则。

### FR-2 双模式提取与降级（P0）

- 模式选择：
  - 未配置 LLM → 仅正则模式；
  - 配置了 LLM → 默认 LLM 模式（正则结果作为兜底/交叉校验）；
  - `--no-llm` 强制纯离线正则。
- LLM 模式：把粘贴文本发给 LLM，要求返回结构化 JSON（链接数组 + 每条的标题/标签/备注）。
- 降级策略：LLM 调用失败（超时 / 网络 / 解析失败）→ 静默回退到正则结果，并在输出中提示「LLM 不可用，已用正则模式」。**核心流程永不因 LLM 失败而中断。**
- 解析要求：容忍 LLM 返回 markdown 代码块包裹的 JSON、多余字段、个别字段缺失。

### FR-3 存储（P0）

- SQLite 数据库，默认路径（跨平台）：
  - Linux/macOS：`~/.local/share/btab/btab.db`（尊重 `XDG_DATA_HOME`）
  - Windows：`%APPDATA%\btab\btab.db`
  - 可用 `--db` 或环境变量 `BTAB_DB` 覆盖。
- 首次运行自动建库建表（`btab init` 可显式初始化）。
- 提供 `btab export`（P1）导出 JSON/CSV，保证数据可迁移。

### FR-4 检索（P0）

- `btab search <query>`：按 URL / 标题 / 标签 / 域名模糊匹配。
- `btab list`：列出全部；支持 `--tag` 过滤、`--sort freq|recent|alpha`。
- 排序规则（核心需求 6）：命中集合内按
  `freq DESC → last_accessed_at DESC → created_at DESC`
  排序；文本相关性只用于过滤/预排序，频次优先（权重可配置，见 FR-6）。
- 输出支持 `--json`（脚本友好）、默认人读表格。
- 分页/上限：`--limit`（默认 20，`0` 表示全部）。

### FR-5 频次与打开（P0）

- `btab open <id|query>`：调用系统默认浏览器打开，成功后该链接 `freq += 1`，更新 `last_accessed_at`。
- 直接命中打开同样计数（打开动作是频次的唯一来源；"再次被粘贴"只计 `seen_count`，不算使用频次）。
- `btab stats`：总链接数、总标签数、总提取次数、Top 10 高频链接。

### FR-6 打标签（P0 手动 / P1 自动）

- 手动：`btab tag <id> add|rm <tag...>`、`btab tag <id> list`；`add` 时支持 `--tag` 一并写入。
- 自动（LLM）：add 或 extract 时若走 LLM，为每条链接生成 2–5 个短标签；标签去重、小写化后写入 tags 表。
- 标签参与检索过滤（`--tag`）与文本匹配（标题/标签命中提升相关性）。

### FR-7 去重与更新（P0）

- `links.url` 唯一索引；插入前做规范化：
  - scheme 与 host 转小写；
  - 去掉默认端口（http:80 / https:443）与末尾多余 `/`（可配置关闭）；
  - 保留 path/query/fragment。
- 重复出现：不新建记录，`seen_count += 1`、`last_seen_at` 更新；若新内容带标题/标签则合并补充。

### FR-8 配置与 LLM（P0）

配置统一遵循优先级链：**命令传参 > 环境变量 > 配置文件 > 默认值**（用户已确认）。

- 配置文件（可选）：`~/.config/btab/config.toml`（可用 `BTAB_CONFIG` 覆盖路径），键名与 env 一致（如 `llm_api_key = "sk-…"`）。
- 环境变量：
  | 变量 | 默认 | 说明 |
  |---|---|---|
  | `BTAB_LLM_BASE_URL` | `https://api.openai.com/v1` | 任意 **OpenAI 兼容**端点（OpenAI / DeepSeek / Moonshot / Ollama(`http://localhost:11434/v1`) / OneAPI 等），**不绑定具体实现** |
  | `BTAB_LLM_API_KEY` | 空 | 为空则 LLM 模式不启用 |
  | `BTAB_LLM_MODEL` | `gpt-4o-mini` | 模型名 |
  | `BTAB_LLM_TIMEOUT` | `60s` | 单次调用超时（慢网关可调大；`btab alter --timeout` 可单次覆盖） |
  | `BTAB_DB` | 见 FR-3 | 数据库路径 |
  | `BTAB_CONFIG` | `~/.config/btab/config.toml` | 配置文件路径 |
- 优先级示例：`btab add --no-llm`（flag）→ `BTAB_LLM_API_KEY`（env）→ `config.toml`（file）→ 内置默认值。
- 隐私：LLM 模式会把**粘贴内容**发送到配置端点；首次使用 LLM 时输出一次提醒，可用 `--no-llm` 完全离线。
- `btab config show` 打印最终生效配置（不打印 API Key），用于排查优先级。
- `btab llm test [text]` 发送一次真实请求验证 endpoint/api_key/model，失败时打印 HTTP 状态码与响应体片段，便于定位「LLM 不可用」的原因。
- `llm_base_url` 兼容 `https://host/v1` 与完整的 `https://host/v1/chat/completions` 两种写法。

### FR-9 浏览器书签导入（P1）

- `btab import chrome|firefox|safari|edge [path]`：读取指定浏览器书签文件/目录，批量入库。
  - Chrome / Edge：`Bookmarks` JSON（默认位置自动探测，如 `~/.config/google-chrome`、`%LOCALAPPDATA%\Google\Chrome\User Data`；也接受显式路径）。
  - Firefox：`places.sqlite`（SQLite 文件，查询 `moz_bookmarks`/`moz_places`）。
  - Safari：`Bookmarks.plist`（macOS）。
- 书签链接走同一套规范化 / 去重 / 入库逻辑；导入来源写入 `links.origin`（如 `import:chrome`），便于统计与区分。
- **逐条 LLM 分析**：导入时对每个书签单独调用一次 LLM，生成中文标题与 1-5 个标签（原书签标题作为上下文），终端下显示 `[i/n]` 进度；`--verbose` 逐条打印结果。单条失败不影响整体，保留浏览器原始标题并计入失败数；`--no-llm` 完全离线（不发请求）。
- **AI 分析过才跳过**：`links.ai_analyzed_at` 记录该链接是否已被 LLM 分析；`link_tags.source`（`manual` / `ai`）记录标签来源。导入时若链接已有分析标记，跳过 LLM 分析与写入（不发请求、不改数据），只计入「已分析跳过」；手工标签（`btab tag add` / `--tag`）不算已分析，仍会送 LLM。`--reanalyze` 可强制重新分析全部链接。`btab tag list` 用「（AI）」标出 AI 标签，便于判断跳过原因。
- **重复导入覆盖历史**（配合 `--reanalyze`）：原位更新（不新增行），标题按本次结果覆盖（`manual` 来源仍优先保留），AI 标签替换为本次分析结果、手工标签保留（`--keep-tags` 改为全部合并）；导入不计入 `seen_count`（导入不等于访问），因此重复导入是幂等的。
- 同一 URL 在多个书签目录出现时只分析、入库一次。
- 支持 `--dry-run` 预览将导入的数量（不调用 LLM、不写库）。
- （P2）书签目录名作为标签继承。

### FR-10 稳定性与工程（P1）

- 所有命令支持 `--help`；错误输出到 stderr，正常输出到 stdout。
- 单元测试覆盖：正则提取用例、IP 校验边界、去重、排序权重、LLM JSON 解析容错。
- 可分发：`.goreleaser.yaml`（P2）多平台构建。

### FR-11 交互式 TUI 输入与模糊选择（P1）

基于 charmbracelet 生态（bubbletea + bubbles + lipgloss）提供两个交互增强点，**仅当 stdin 为 TTY 且命令带交互意图时启用**，否则自动回退到非交互模式：

- **交互输入（类 `gum input` / `gum write`）**：
  - `btab add`（无参数或 `-i`）：打开多行编辑器（bubbles textarea，类 `gum write`）粘贴/输入内容，确认后走提取入库流程。
  - `btab add --input`（单行，类 `gum input`）：单行输入框。
  - 交互输入的内容与 `btab add "text"` 完全等价，后续流程共用。
- **模糊搜索选择器（类 `gum filter`/`gum choose`）**：
  - `btab search` / `btab open` / `btab list`（无参数或 `-i`）：顶部输入框即时模糊过滤（bubbles textinput + 模糊匹配库），列表按频次/相关性排序，↑↓/j k 选择，回车确认（search 回显、open 直接打开并计数）。
- 依赖：`github.com/charmbracelet/bubbletea`、`bubbles`、`lipgloss`、`github.com/sahilm/fuzzy`。
- **选择器列表**：自绘滚动列表（每条 2 行：标题+URL / 标签），↑↓/`ctrl+p`/`ctrl+n`/`Home`/`End`/`PgUp`/`PgDn`，最多一屏 10 条，底部提示匹配数量；不再使用 `bubbles/list` 的分页（曾导致一屏一条、需用 ←/→ 翻页）。
- **排序规则**：字面命中优先于散落的子序列命中（否则搜 `501` 会把只含 `50…0…1` 的链接排到真正含 `501` 的链接前面）；字面命中按字段加权：标签精确 > 标签包含 > 标题 > URL > 域名，同层内位置越靠前、命中在词首（`ui` 命中 `/ui#` 而非 `guide`）越优先；多关键词按空格分词、全部词都需命中（AND），分数累加，同分保持频次顺序（稳定排序）。
- 工程约束：TUI 代码与核心逻辑解耦（internal/tui 只做「获取输入 / 返回选择结果」，不含业务逻辑），非交互路径始终可独立测试。

### FR-12 标题与标签修改：`btab alter`（P1）

- `btab alter [id|关键字…]`：单个数字参数按 id 直接定位；否则参数按空格合并为一个检索串，先模糊排序再在终端中选择要修改的那条（与 `open` 共用选择器与排序规则），非 TTY 时提示改用非交互参数。
- **LLM 优先，自然语言修改**：配置 LLM 时只需一句话（如「标题改成 Go 官方文档，删掉 go，加个 docs」），模型返回**修改后的完整标题与标签集合**；展示 `标题: 旧 → 新` / `+ 标签` / `- 标签` 差异并要求 `Y/n` 确认后才落库。模型未返回 `tags` 字段视为「标签不改」，返回 `[]` 视为「清空标签」。
- **手动兜底**：未配置 LLM、`--no-llm`、或模型调用失败/超时，自动降级为逐项输入（标题、标签），预填当前值，回车保持不变、`Esc` 取消；失败原因打印到 stderr。
- **非交互入口**：`--title`、`--add-tags`、`--rm-tags`（逗号分隔），供脚本与批量操作；`--timeout` 可临时放宽本次 LLM 超时（慢网关）。
- 落库：标题写 `links.title`；标签整体替换并记为 `manual` 来源，因此后续 `import --reanalyze` 只刷新 AI 标签、不会覆盖用户手改的结果。
- 输出：每条变更逐项列出（`标题: 旧 → 新`、`+ 标签`、`- 标签`），无变化时提示「没有变化」。
- 交互流程可测试：交互点（prompt / picker / TTY 判断）以包级变量注入，测试用脚本化桩驱动，不启动真实 TUI。

---

## 4. 非功能需求

| 项 | 要求 |
|---|---|
| 性能 | 万级链接下 `add`/`search` 响应 < 200ms（本地，无 LLM）；LLM 模式耗时为模型延迟 |
| 平台 | Linux / macOS / Windows，x64 + arm64；纯 Go + modernc SQLite（无 CGO），可用 `GOOS`/`GOARCH` 直接交叉编译 |
| 换行 | 输入内容按行处理时统一剥离 `\r`（CRLF→LF）；输出换行统一 `\n`（终端天然兼容）；仓库 `.gitattributes` 固定 LF；路径一律 `filepath`/`os.UserConfigDir`，不硬编码分隔符 |
| 离线 | 无 LLM 配置时全功能（除 LLM 相关）可用，不联网 |
| 数据 | 单 SQLite 文件，可备份、可导出 |
| 兼容 | `--json` 输出保证稳定字段名，供脚本消费 |
| 配置 | 优先级统一：命令传参 > 环境变量 > 配置文件 > 默认值；`btab config show` 可查最终生效值 |
| 交互 | 仅 TTY 下启用 TUI（`btab add`/`search`/`open`/`list` 无参数或 `-i`）；管道/重定向/CI 环境自动非交互 |
| 安全 | 不在日志中打印 API Key；粘贴文本仅按需发送给已配置的 LLM |

---

## 5. 技术方案与备选对比（Approaches）

| 决策点 | 方案 A（选定） | 方案 B | 方案 C | 理由 |
|---|---|---|---|---|
| CLI 框架 | **Cobra** | stdlib `flag` | bubbletea TUI | 多子命令层级（add/search/list/open/tag/rm/stats）天然适合 Cobra；stdlib flag 一多命令就乱；TUI 对管道/脚本不友好且工作量大 |
| SQLite 驱动 | **modernc.org/sqlite** | mattn/go-sqlite3 | — | 纯 Go、无 CGO，跨平台编译零配置；mattn 性能略优但需 C 编译器，CI 与用户侧构建都麻烦 |
| LLM 集成 | **net/http 直调 OpenAI 兼容 API** | 调外部 CLI（`ollama`/`llm`） | 各家官方 SDK | 零额外依赖，一份实现兼容 OpenAI/DeepSeek/Ollama/OneAPI 等一切兼容端点；外部 CLI 强依赖用户安装；官方 SDK 是重复轮子 |
| 检索实现 | **LIKE + 索引 + 内存评分（v1）** | SQLite FTS5 全文索引 | — | v1 数据量小，LIKE 足够且逻辑直观；FTS5(bm25) 留作 P2 优化项，schema 预留迁移空间 |
| 配置 | **viper：flag > env > config 文件 > 默认** | 手写配置合并器 | 仅环境变量 | 用户已定优先级链，viper 原生支持（显式 Set > flag > env > config > default），免手写合并逻辑；仅环境变量无法满足优先级链 |
| TUI | **charmbracelet 库（bubbletea + bubbles + lipgloss + 模糊匹配库）** | 外部依赖 `gum` 二进制 | 无 TUI | 用户指定 charmbracelet 生态；gum 本身即基于该栈构建，直接集成库免去额外安装依赖；模糊选择用 bubbles 输入框 + 模糊匹配库（如 `sahilm/fuzzy`），体验等同 `gum filter` |
| 跨平台构建 | **justfile 工程任务 + `GOOS`/`GOARCH` 交叉编译** | goreleaser（P2 再上） | 单一平台脚本 | 选 CGO=0（modernc 驱动），交叉编译无需 C 工具链，`just build-all` 一条命令出 mac/linux/windows × amd64/arm64 |

### 依赖清单（拟定）

- `github.com/spf13/cobra`
- `github.com/spf13/viper`（配置：flag > env > config 文件 > 默认）
- `modernc.org/sqlite`
- `github.com/charmbracelet/bubbletea` / `bubbles` / `lipgloss`（交互式 TUI）
- `github.com/sahilm/fuzzy`（模糊匹配）
- 其余用标准库（`net/http`、`encoding/json`、`regexp`、`os/exec` 等）
- 测试框架用标准库 `testing`

### 目录结构（拟定）

```
browser-tab/
├── cmd/btab/main.go          # 入口
├── internal/
│   ├── cli/                  # cobra 命令定义与参数解析
│   │   ├── root.go
│   │   ├── add.go
│   │   ├── search.go
│   │   ├── list.go
│   │   ├── open.go
│   │   ├── tag.go
│   │   ├── rm.go
│   │   ├── stats.go
│   │   └── extract.go
│   ├── extract/              # 正则提取器（scheme/IP/IP:port、后处理、白名单）
│   │   └── extract_test.go
│   ├── llm/                  # OpenAI 兼容客户端、JSON 解析容错、降级
│   ├── store/                # SQLite 建表、CRUD、检索、排序、去重
│   ├── tui/                  # bubbletea 交互：输入编辑器、模糊选择器（无业务逻辑）
│   └── model/                # Link / Tag / 提取结果 类型
├── docs/requirements.md      # 本文档
├── docs/sqlite-schema.md     # SQLite 表结构设计（DDL/索引/检索）
├── README.md
├── justfile                  # 开发任务
├── go.mod / go.sum
└── .goreleaser.yaml (P2)
```

---

## 6. 数据模型

完整表结构设计（DDL / 索引 / 业务规则映射 / 检索 SQL / FTS5 预留 / 迁移策略）见 **[docs/sqlite-schema.md](sqlite-schema.md)**。

概要：

- `links`（核心）：`url` 唯一（规范化去重），`scheme/host/port` 供快速过滤，`freq`（打开次数，检索主权重）与 `seen_count`（被粘贴次数）语义分离，`origin`（`manual` / `import:chrome` 等），全套时间戳为 TEXT ISO-8601 UTC（可字典序排序）。
- `tags` / `link_tags`：多对多，`name` 大小写不敏感唯一；`link_tags` 用 `WITHOUT ROWID`，删除链接后孤儿标签由触发器清理。
- `extractions`：每次 add/extract 的审计流水（mode / link_count）。
- `meta`：`schema_version`，顺序迁移策略。
- 连接 PRAGMA：`foreign_keys=ON`、`journal_mode=WAL`、`synchronous=NORMAL`、`busy_timeout=5000`。
- 去重：`url UNIQUE` + UPSERT（`ON CONFLICT DO UPDATE`，`seen_count +1`），无需先查后插。
- 检索（核心需求 6）：v1 用 LIKE + 索引，排序 `ORDER BY freq DESC, last_accessed_at DESC, created_at DESC`；P2 预留 contentless FTS5 + bm25 加权（应用层同步）。

---

## 7. 命令行接口（拟定）

```
btab add [flags] [text|-]       提取链接并入库        --no-llm --tag t --title t --note；无参数/`-i` 进入交互输入(类 gum write，`--input` 单行类 gum input)
btab extract [flags] [text|-]   只提取、不写库(干跑)  --no-llm --json
btab search [query] [flags]     检索                  --tag t --limit n --json；无参数/`-i` 进入模糊选择器
btab list [flags]               全部列出              --tag t --sort freq|recent|alpha --json；`-i` 进入模糊选择器
btab open [id|query] [flags]    浏览器打开, freq+1    无参数/`-i` 先模糊选择
btab tag <id> add|rm <tag...>   管理标签              (alias: t)
btab rm <ids...>                删除                  --yes
btab stats                      统计概览
btab init                       初始化数据库
btab export <path>              导出 JSON/CSV (P1)
btab import <browser> [path]    导入书签(逐条 LLM 分析, 已有标签跳过)  --reanalyze --keep-tags --dry-run --no-llm -v
btab config show                打印生效配置(不打印 Key)
btab llm test [text]            LLM 连通性测试, 失败打印上游真实错误
btab completion [bash|zsh|fish|powershell]  shell 补全；不带参数打印安装方法
```

### 示例会话

```bash
# 粘贴含链接的内容(含裸 IP)
btab add "看下这篇 https://example.com/post/1 和 ftp://files.host/share, 服务在 10.0.0.5:8080"
# → 入库 3 条: example.com/post/1、files.host/share、10.0.0.5:8080

# 只提取不保存
btab extract --json "10.0.0.5:8080 https://example.com"

# 检索(高频优先)
btab search example
btab search nginx --tag 运维

# 打开并计数
btab open 12

# 手动打标签
btab tag 12 add 运维 文档

# 导入浏览器书签（自动探测默认位置，或指定文件）
btab import chrome
btab import firefox ~/.mozilla/firefox/xxxx.default/places.sqlite

# 交互式：类似 gum write 粘贴内容入库；单行类似 gum input
btab add            # 多行编辑器
btab add --input    # 单行输入

# 交互式：模糊搜索并打开
btab search         # 输入即过滤、回车打开
btab open           # 先模糊选择再打开
```

---

## 8. 实施计划（里程碑）

| 里程碑 | 内容 | 验收 |
|---|---|---|
| M0 骨架 | cobra 框架、viper 配置链（flag > env > config > 默认）、`init`/`config show`/root、DB 路径解析、建表；justfile 工程任务（format/vet/test/build/build-all）与 `.gitattributes`（LF） | `btab init` 后生成本地 db；`btab config show` 正确反映优先级；`just format`/`just build-all` 可用 |
| M1 提取入库 | 正则提取器(全部格式+后处理+去重)、`add`/`extract`/`list`/`rm`；TUI 交互输入(类 gum write/input) | 粘贴含 http/https/ftp/裸 IP/IP:port 的文本，全部正确入库且去重 |
| M2 检索与频次 | `search`/`open`/`stats`、排序规则、`--json`；TUI 模糊选择器(类 gum filter) | `btab open` 后该链接在检索中排前 |
| M3 LLM | OpenAI 兼容客户端、`add --llm` 标题+标签、降级、tag 命令 | 配好 `BTAB_LLM_*` 后 add 自动出标签；断网时自动降级为正则 |
| M4 书签导入 | Chrome/Edge `Bookmarks` JSON、Firefox `places.sqlite`、Safari `Bookmarks.plist` 解析；`--dry-run`；origin 标记 | `btab import chrome` 后书签全部入库、与已有链接去重、标注 `import:chrome` |
| M5 打磨 | 测试补全、completion、export、goreleaser、README 完善 | CI 全绿，产出多平台二进制 |

---

## 9. 验收标准（汇总）

1. `btab add` 能正确提取并去重存储 http/https/ftp 及裸 IP、IP:端口 链接（FR-1）。
2. 不配置 LLM 时全流程离线可用，无任何网络调用（FR-2/非功能）。
3. 配置 `BTAB_LLM_*` 后自动生成标题与标签；LLM 故障时自动降级且不中断（FR-2/FR-8）。
4. 重复粘贴同一链接只更新计数，不产生新记录（FR-7）。
5. `btab search` 中频次更高的链接稳定排前；`--json` 字段稳定（FR-4/非功能）。
6. 数据可 `export`，DB 为单文件可备份（FR-3/非功能）。
7. `btab import chrome|firefox` 能批量导入书签并走同一套去重/规范化（FR-9）。
8. 配置严格按「命令传参 > 环境变量 > 配置文件 > 默认值」生效，`btab config show` 显示最终值且不泄漏 Key（FR-8）。
9. TTY 下 `btab add` 进入交互编辑器、`btab search`/`btab open` 支持模糊选择；管道/脚本下自动非交互（FR-11/非功能）。
10. `just format` 后代码 gofmt 合规、`just build-all` 产出 mac/linux/windows × amd64/arm64 六份产物（无 CGO）；同一粘贴文本在三平台提取结果一致，含 CRLF 输入（FR-10/非功能）。

---

## 10. 已确认与遗留（2026-12-23 评审）

| # | 项 | 结论 |
|---|---|---|
| 1 | 浏览器集成范围 | **支持书签导入**（Chrome/Firefox/Safari/Edge，见 FR-9）；不做历史导入与双向同步 |
| 2 | LLM 提供商 | 使用 **OpenAI 兼容 base URL**，不绑定具体实现（DeepSeek / Ollama / OpenAI / OneAPI 均可） |
| 3 | `btab open` | **要**：自动打开浏览器，作为 freq 的主要来源 |
| 4 | 二进制 / 命令名 | 沿用默认 **`btab`**（未收到反馈，可随时改） |
| 5 | 无 scheme 域名提取 | 默认只交给 LLM，正则不强提取（后续可开实验性规则） |
| 6 | 配置优先级 | **命令传参 > 环境变量 > 配置文件 > 默认值**（viper 实现） |
| 7 | 交互式 TUI | 采用 **charmbracelet 栈**（bubbletea + bubbles + lipgloss），交互输入类 `gum input`/`gum write`，模糊选择类 `gum filter`（FR-11） |

遗留可选项（不阻塞 v1）：书签目录名作为标签继承（P2）、导出 CSV（P1）、goreleaser 多平台发布（P2）。
