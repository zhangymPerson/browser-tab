# browser-tab 核心 CLI 实施计划（M0-M2 + TUI）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现可独立运行的 `btab` 核心 CLI：粘贴内容正则提取链接入库（SQLite）、检索/列表/打开/统计（高频优先排序）、以及 gum 式交互输入与模糊选择 TUI。

**Architecture:** Cobra 命令树承载所有子命令；viper 实现「flag > env > config 文件 > 默认」配置链；`internal/store` 封装 modernc.org/sqlite（PRAGMA + 顺序迁移 + UPSERT 去重）；`internal/extract` 为纯函数正则提取器；`internal/tui` 用 bubbletea/bubbles 提供交互输入与模糊选择器，仅作「获取输入/返回选择」，不含业务逻辑。全部写入经过：错误→stderr、结果→stdout、`--json` 稳定字段。

**Tech Stack:** Go 1.27+ / cobra / viper / modernc.org/sqlite / bubbletea / bubbles / lipgloss / sahilm/fuzzy

**Spec:**
- `docs/requirements.md`（功能需求 FR-1…FR-8、FR-10、FR-11；命令接口 §7；验收标准 §9）
- `docs/sqlite-schema.md`（DDL/索引/检索 SQL/迁移 §3-§8）

## Global Constraints

- Go ≥ 1.27，module `browser-tab`，二进制名 `btab`，入口 `cmd/btab/main.go`。
- 依赖白名单：cobra、viper、modernc.org/sqlite、bubbletea、bubbles、lipgloss、sahilm/fuzzy；其余只用标准库。
- 无 CGO（modernc），路径一律 `filepath`；输入内容剥离 `\r`（CRLF 兼容），输出换行统一 `\n`。
- DB 默认路径：Linux/macOS `~/.local/share/btab/btab.db`（尊重 `XDG_DATA_HOME`）、Windows `%APPDATA%\btab\btab.db`；`--db` / `BTAB_DB` 覆盖。
- 配置优先级：**flag > env > config 文件 > 默认**；env 前缀 `BTAB_`（`llm.base_url` ↔ `BTAB_LLM_BASE_URL`）；config 文件 `~/.config/btab/config.toml`（`BTAB_CONFIG` 覆盖）。
- LLM 相关 env（本计划只读入不调用）：`BTAB_LLM_BASE_URL` 默认 `https://api.openai.com/v1`、`BTAB_LLM_API_KEY`（空=禁用）、`BTAB_LLM_MODEL` 默认 `gpt-4o-mini`、`BTAB_LLM_TIMEOUT` 默认 `30s`。
- 时间戳一律 TEXT ISO-8601 UTC（`datetime('now')`），应用层存/读字符串，排序依赖字典序。
- 输出约定：错误→stderr、正常→stdout；`--json` 字段名稳定（模型 json tag 见 Task 3）。
- 本项目规范：TDD（先写失败测试）；每个 Task 一个 commit；实现时遵循 go-script-writer 技能（Cobra/bubbletea/viper 模式）。

## Review Focus

以下输入类/失败模式不会由任何单一需求用例覆盖，但真实用户会撞上；每一条已在对应 Task 的测试中钉死：

1. **Windows 粘贴的 CRLF 文本**（`\r\n`）：按行提取时 `\r` 不得残留进 URL。→ Task 4 extract 测试 + Task 5 stdin 测试。
2. **裸 IP / IP:端口 无 scheme**：`10.0.0.5:8080` 默认按 `http://10.0.0.5:8080` 入库（否则浏览器无法打开）。→ Task 4 测试钉死。
3. **无 scheme 域名与中文小数**：`example.com/path`、句子中的 `1.5 版本` 是正文不是链接，正则**不得**误提取（留给 LLM）。→ Task 4 测试钉死。
4. **IPv4 越界 / 端口越界**：`999.1.1.1`、`10.0.0.5:99999` 必须被拒绝。→ Task 4 测试钉死。
5. **检索词含 LIKE 通配符**：搜索 `100%` 或 `_` 时按字面匹配，不得匹配全部。→ Task 7 测试钉死。
6. **空输入 / 无链接输入**：`btab add ""` 提示警告、不写库、不崩溃（exit 0）。→ Task 5 测试钉死。

---

### Task 1: 项目骨架与根命令

**Files:**
- Create: `go.mod`、`cmd/btab/main.go`、`internal/cli/root.go`、`internal/cli/root_test.go`

**Interfaces:**
- Consumes: —
- Produces:
  - `var Version = "0.1.0-dev"`（可被 ldflags 覆盖）
  - `func NewRootCmd() *cobra.Command` — Use: `btab`；持久 flag：`--db string`（默认 ""，空=自动解析）、`--config string`（默认 ""，空=默认路径）；版本子命令 `btab version`；根命令无子命令时打印 help。
  - `func Execute() int` — 调 root.Execute()，返回退出码（0 成功 / 1 错误），供 main 使用。

- [ ] **Step 1: 写失败测试 `internal/cli/root_test.go`**

```go
func TestRootHelp(t *testing.T) { /* SetArgs(nil) → 输出包含 "btab" 与 "add"，无错误 */ }
func TestVersionCmd(t *testing.T) { /* SetArgs("version") → 输出包含 Version */ }
func TestUnknownCommand(t *testing.T) { /* SetArgs("nope") → err != nil */ }
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/cli/ -run 'TestRoot|TestVersion|TestUnknown'`
Expected: FAIL（package 不存在）

- [ ] **Step 3: 实现骨架**

`go mod init browser-tab`；main.go 调 `os.Exit(cli.Execute())`；root.go 用 cobra 定义根命令（SilenceErrors/SilenceUsage 交给 Execute 处理错误输出到 stderr）、version 子命令、help 由 cobra 提供。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/cli/ -run 'TestRoot|TestVersion|TestUnknown'`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add go.mod cmd/btab/main.go internal/cli/root.go internal/cli/root_test.go
git commit -m "add cobra skeleton and root/version commands"
```

### Task 2: 配置层（路径解析 + viper 优先级链 + config show）

**Files:**
- Create: `internal/config/config.go`、`internal/config/config_test.go`、`internal/cli/config.go`
- Modify: `internal/cli/root.go`（注册 `config show` 子命令）

**Interfaces:**
- Consumes: Task 1 的 `--db`、`--config` 持久 flag。
- Produces:
  - `type Config struct { DBPath, ConfigFile string; LLMBaseURL, LLMAPIKey, LLMModel string; LLMTimeout time.Duration }`
  - `func DefaultDBPath() (string, error)` — `XDG_DATA_HOME`/`~/.local/share`+`btab/btab.db`；Windows `%APPDATA%\btab\btab.db`
  - `func DefaultConfigPath() (string, error)` — `XDG_CONFIG_HOME`/`~/.config`+`btab/config.toml`；Windows `%APPDATA%\btab\config.toml`
  - `func Load(dbFlag, configFlag string) (*Config, error)` — viper：`SetDefault`（含 `llm.timeout: 30s`、`llm.base_url: https://api.openai.com/v1`、`llm.model: gpt-4o-mini`）→ `SetConfigFile`（flag 或默认路径）→ `ReadInConfig`（不存在不报错）→ `AutomaticEnv` 前缀 `BTAB` + 下划线替换 → `BindPFlag("db", --db)`；最终 DBPath 取 `--db` > `BTAB_DB` > config 文件 > `DefaultDBPath()`。
  - `btab config show` — 打印 db/config 路径与 LLM 各键（API Key 以 `sk-***` 脱敏），按优先级来源标注。

- [ ] **Step 1: 写失败测试 `internal/config/config_test.go`**

```go
func TestDefaults(t *testing.T)      // 无 env/flag/file → base_url 默认、timeout 30s、DBPath=DefaultDBPath()
func TestEnvOverride(t *testing.T)   // t.Setenv("BTAB_LLM_MODEL","deepseek-chat") → 生效
func TestFileOverride(t *testing.T)  // t.TempDir 写 config.toml: llm_model="local-m"; Load 后生效且优先于 default
func TestFlagOverEnv(t *testing.T)   // dbFlag="/tmp/x.db" + t.Setenv("BTAB_DB","/tmp/y.db") → 取 flag
func TestMissingConfigFile(t *testing.T) // 不存在的 --config 路径 → 不报错，走默认
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/config/`
Expected: FAIL（package 不存在）

- [ ] **Step 3: 实现 `Load` 与路径解析**

按 Interfaces 中 viper 组合顺序实现；`config show` 子命令打印 Load 结果。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/config/ && go test ./internal/cli/ -run ConfigShow`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/config/config.go internal/config/config_test.go internal/cli/config.go internal/cli/root.go
git commit -m "add config layer with flag>env>file>default precedence and config show"
```

### Task 3: SQLite 存储层（schema v1 + 迁移 + 基础写入）+ init 命令

**Files:**
- Create: `internal/model/link.go`、`internal/store/store.go`、`internal/store/migrations.go`、`internal/store/store_test.go`、`internal/cli/init.go`、`internal/cli/init_test.go`

**Interfaces:**
- Consumes: Task 2 `Config.DBPath`。
- Produces:
  - `type Link struct { ID int64; URL, RawURL, Scheme, Host string; Port *int; Title, Note string; Freq, SeenCount int64; Origin string; FirstSeenAt, LastSeenAt, LastAccessedAt, CreatedAt, UpdatedAt string }` — json tags 固定：`id,url,raw_url,scheme,host,port,title,note,freq,seen_count,origin,first_seen_at,last_seen_at,last_accessed_at,created_at,updated_at`
  - `type LinkWithTags struct { Link; Tags []string }`
  - `type Extraction struct { Source, Mode string; InputLen, LinkCount int }`
  - `func Open(path string) (*Store, error)` — `os.MkdirAll` 父目录；`sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)")`；迁移
  - `func (s *Store) Close() error`
  - `func (s *Store) UpsertLink(l Link) (id int64, inserted bool, err error)` — `INSERT ... ON CONFLICT(url) DO UPDATE SET seen_count=seen_count+1, last_seen_at=datetime('now'), title=COALESCE(NULLIF(excluded.title,''),links.title), origin=CASE WHEN links.origin='manual' THEN excluded.origin ELSE links.origin END RETURNING id, seen_count`；`inserted = seen_count==1`
  - `func (s *Store) AddTags(linkID int64, names []string) error` — 应用层小写 + 去重；`INSERT INTO tags ON CONFLICT(name) DO NOTHING` + `INSERT OR IGNORE INTO link_tags`
  - `func (s *Store) RecordExtraction(e Extraction) error`
  - `btab init [--db path]` — 解析配置 → `store.Open`（自动建库迁移）→ Close → stdout `数据库已初始化: <path>`；库已存在则输出 `数据库已存在: <path>`。
- Schema 与索引、触发器：逐字使用 `docs/sqlite-schema.md` §3 的 5 张表 + 4 索引 + 2 触发器；`meta.schema_version='1'`。

- [ ] **Step 1: 写失败测试 `internal/store/store_test.go`**

```go
func TestOpenCreatesSchema(t *testing.T)  // t.TempDir 打开后：sqlite_master 中 5 张表+2 索引(任意)+2 触发器存在；meta schema_version=1
func TestUpsertDedup(t *testing.T)        // 同 URL 插两次 → 行数 1、seen_count=2、第二次 inserted=false
func TestUpsertTitleMerge(t *testing.T)   // 先无 title，后带 title 冲突 → title 被合并
func TestAddTagsLowerDedup(t *testing.T)  // {"运维","运维","Web"} → tags 仅 2 个（小写去重），link_tags 2 条
func TestForeignKeyCascade(t *testing.T)  // 删 link → link_tags 空
func TestMkdirAll(t *testing.T)           // 路径含不存在多级目录 → Open 成功
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/store/`
Expected: FAIL（package 不存在）

- [ ] **Step 3: 实现模型与存储层**

model 结构 + migrations.go（按 sqlite-schema §3 的 DDL 常量，先查 `meta.schema_version`，无则执行 0001 建全部表 + 写 version=1）+ store.go 按 Interfaces。

- [ ] **Step 4: 运行确认通过（store）**

Run: `go test ./internal/store/`
Expected: PASS

- [ ] **Step 5: 写失败测试 `internal/cli/init_test.go`**

```go
func TestInitCreatesDB(t *testing.T)      // init --db <t.TempDir()>/nested/btab.db → 文件存在，stdout 含路径
func TestInitExisting(t *testing.T)       // 已存在的库再 init → stdout 含 "数据库已存在"，数据不丢
```

- [ ] **Step 6: 运行确认失败**

Run: `go test ./internal/cli/ -run TestInit`
Expected: FAIL（init 命令不存在）

- [ ] **Step 7: 实现 `btab init`**

cli/init.go：config.Load → store.Open → Close → 按 Interfaces 输出。

- [ ] **Step 8: 运行确认通过**

Run: `go test ./internal/store/ ./internal/cli/ -run 'TestOpen|TestUpsert|TestAddTags|TestForeignKey|TestMkdirAll|TestInit'`
Expected: PASS

- [ ] **Step 9: 提交**

```bash
git add internal/model/link.go internal/store/store.go internal/store/migrations.go internal/store/store_test.go internal/cli/init.go internal/cli/init_test.go
git commit -m "add sqlite store with schema v1, upsert dedup, tags, audit and init command"
```

### Task 4: 正则提取器

**Files:**
- Create: `internal/extract/extract.go`、`internal/extract/extract_test.go`

**Interfaces:**
- Consumes: —
- Produces:
  - `type Extracted struct { URL, Raw, Scheme, Host string; Port int }`（`Port==0` 表示无显式端口）
  - `func Extract(text string) []Extracted` — 先 `strings.ReplaceAll(text, "\r", "")`；scheme 白名单 `http,https,ftp,ftps,sftp,ssh,file,ws,wss`；裸 IPv4 逐段 0-255 校验、可选 `:端口`（1-65535）→ scheme 固定 `http`、URL=`http://<ip>[:port]`；去首尾空白与成对标点 `'"<>()[]{}，。；：（）【】`；保留 `?query` 与 `#fragment`；输入内去重（保序取首）。
  - `func Normalize(raw string) (Extracted, error)` — 单条规范化（供测试与后续 LLM 结果入库用）。

- [ ] **Step 1: 写失败测试 `internal/extract/extract_test.go`**

```go
// 表驱动：input → 期望 URL 列表
{"https://example.com/a"                              → [https://example.com/a]}
{"ftp://files.host/share"                             → [ftp://files.host/share]}
{"10.0.0.5"                                           → [http://10.0.0.5]}
{"10.0.0.5:8080"                                      → [http://10.0.0.5:8080]}
{"https://example.com/a, 和 https://b.com?x=1&y=2"    → [https://example.com/a https://b.com?x=1&y=2]}
{"看下 1.5 的版本，example.com/path 不在正则范围"       → []}
{"999.1.1.1 和 10.0.0.5:99999 都非法"                  → []}
{"行1\r\nhttps://example.com 行2"                     → [https://example.com]}
{"https://a.com https://a.com https://b.com"          → [https://a.com https://b.com]}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/extract/`
Expected: FAIL（package 不存在）

- [ ] **Step 3: 实现 `Extract` / `Normalize`**

正则 + 后处理 + 去重；裸 IP 统一 `http://`（Review Focus 2 钉死）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/extract/`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/extract/extract.go internal/extract/extract_test.go
git commit -m "add regex extractor for urls, bare IPs and IP:port with validation"
```

### Task 5: add / extract 命令（提取→入库→审计）

**Files:**
- Create: `internal/cli/add.go`、`internal/cli/extract.go`、`internal/cli/add_test.go`
- Modify: `internal/cli/root.go`（注册子命令、全局 `--db`/`--config` 解析进 config）

**Interfaces:**
- Consumes: Task 2 `config.Load`、Task 3 `store.Open/UpsertLink/AddTags/RecordExtraction`、Task 4 `extract.Extract`。
- Produces:
  - `btab add [text|-] [--no-llm] [--tag t]... [--title s] [--note s]` — `-` 或 stdin 管道读文本；空文本→stderr 警告「未提取到任何链接」、exit 0、不写库（Review Focus 6）；`--no-llm` 本计划仅存入 `Config`（LLM 未实现，无效果）；入库后 stdout 摘要（入库 n 条，其中新增 x 条 / 更新 y 条，含 tags）。
  - `btab extract [text|-] [--json]` — 只提取不写库，stdout 输出 URL（`--json` 输出 `Extracted` 数组）。
- 交互输入（`btab add` 无参数）在 Task 8 接入；本任务无参数且非 TTY → stderr 错误、exit 1。

- [ ] **Step 1: 写失败测试 `internal/cli/add_test.go`（真实临时库集成）**

```go
func TestAddExtractsAndStores(t *testing.T) // add "https://a.com https://b.com ftp://c" → 库 3 行；stdout 含 "3"
func TestAddDedupOnReAdd(t *testing.T)      // 两次 add 同 URL → 仍 1 行，seen_count=2
func TestAddTags(t *testing.T)              // --tag 运维 --tag web → link_tags 2 条
func TestAddEmptyWarnsNoRows(t *testing.T)  // add "" → exit 0、stderr 警告、库 0 行
func TestAddStdinCRLF(t *testing.T)         // stdin "a.com 无效\r\nhttps://a.com" → 仅 1 条且 url 无 \r
func TestExtractDryRun(t *testing.T)        // extract --json → 输出 JSON、库 0 行
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/cli/ -run TestAdd|TestExtract`
Expected: FAIL（子命令/方法不存在）

- [ ] **Step 3: 实现两个子命令**

add：读文本（arg 或 stdin）→ Extract → 逐个 UpsertLink（origin="manual"）→ AddTags → RecordExtraction(mode="regex") → 摘要；extract：Extract → 打印。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/cli/ -run TestAdd|TestExtract`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/cli/add.go internal/cli/extract.go internal/cli/add_test.go internal/cli/root.go
git commit -m "add add/extract commands storing extracted links with dedup and tags"
```

### Task 6: list / rm / tag 命令与输出格式

**Files:**
- Create: `internal/cli/list.go`、`internal/cli/rm.go`、`internal/cli/tag.go`、`internal/cli/list_test.go`
- Modify: `internal/store/store.go`（+List/Delete/TagAdd/TagRemove/Tags）

**Interfaces:**
- Consumes: Task 3 store、Task 5 的入库数据。
- Produces:
  - `func (s *Store) List(sort, tag string) ([]LinkWithTags, error)` — sort ∈ `freq|recent|alpha`（默认 freq）；SQL 见 sqlite-schema §5.3；`tag` 非空时过滤；查询时聚合并行 `tags`（`GROUP_CONCAT` 按 id）。
  - `func (s *Store) Delete(ids []int64) error` — `DELETE FROM links WHERE id IN (…)`，返回受影响行数。
  - `func (s *Store) TagAdd(linkID int64, names []string) error` — 复用 Task 3 AddTags 逻辑。
  - `func (s *Store) TagRemove(linkID int64, names []string) error` — 删除指定 link_tags 映射。
  - `func (s *Store) Tags(linkID int64) ([]string, error)` — 该链接的全部标签（升序）。
  - `btab list [--tag t] [--sort freq|recent|alpha] [--json]` — 表格输出列：id/url/title/tags/freq/seen/last_accessed；`--json` 输出 `LinkWithTags` 数组（字段名见 Task 3 固定）。
  - `btab rm <ids...>` — 直接删除（ID 即显式确认，无需交互确认）；输出删除条数。
  - `btab tag <id> add|rm <tag...>`（alias `t`）— 手动打/删标签；`btab tag <id> list` 显示该链接标签。

- [ ] **Step 1: 写失败测试 `internal/cli/list_test.go`**

```go
func TestListFreqSort(t *testing.T)      // 造 2 条，open 高频那条后 list 默认排序第一条是它
func TestListRecentSort(t *testing.T)    // --sort recent 按 last_accessed 排序
func TestListTagFilter(t *testing.T)     // --tag 运维 只返回带该标签的
func TestListJSONStableFields(t *testing.T) // --json → keys 与 Task 3 json tag 完全一致
func TestRmDeletesAndCleansTags(t *testing.T) // rm 1 → 行数减、link_tags 清空、孤儿 tags 清理(触发器)
func TestTagAddRemoveList(t *testing.T)  // tag 1 add 运维 web → 2 条；tag 1 rm 运维 → 1 条；tag 1 list → [web]
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/cli/ -run TestList|TestRm|TestTag`
Expected: FAIL

- [ ] **Step 3: 实现**

store.List/Delete/TagAdd/TagRemove/Tags + list/rm/tag 命令 + 表格/JSON 输出。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/cli/ -run TestList|TestRm|TestTag`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/store/store.go internal/cli/list.go internal/cli/rm.go internal/cli/tag.go internal/cli/list_test.go
git commit -m "add list with sort/tag filter, rm with cascade cleanup and tag management"
```

### Task 7: search / open / stats 命令（频次优先排序）

**Files:**
- Create: `internal/cli/search.go`、`internal/cli/open.go`、`internal/cli/stats.go`、`internal/cli/search_test.go`
- Modify: `internal/store/store.go`（+Search/Get/Open/Stats）、`internal/model/link.go`（+Stats）

**Interfaces:**
- Consumes: Task 3 store、Task 6 List 的排序思路。
- Produces:
  - `func (s *Store) Search(k, tag string, limit int) ([]LinkWithTags, error)` — `url/title/host/tags` 四路 LIKE 并集；LIKE 通配符转义：`\` `%` `_` → `ESCAPE '\'`（Review Focus 5）；`limit<=0` 表示不限制；ORDER BY `freq DESC, last_accessed_at DESC, created_at DESC`。
  - `func (s *Store) Get(id int64) (LinkWithTags, error)` — 无行 → 返回明确错误。
  - `func (s *Store) Open(id int64) error` — `freq=freq+1, last_accessed_at=datetime('now')`。
  - `type Stats struct { Links, Tags, Extractions int; Top []Link }`
  - `func (s *Store) Stats() (Stats, error)` — SQL 见 sqlite-schema §5.4。
  - `btab search [query] [--tag t] [--limit n 默认20] [--json]`；`btab open <id|query>` — query 时取 Search 第一行（无命中→错误）；`btab stats`。

- [ ] **Step 1: 写失败测试 `internal/cli/search_test.go`**

```go
func TestSearchMatches(t *testing.T)        // 造数据：按 title/url/host/tag 关键字分别命中
func TestSearchFreqFirst(t *testing.T)      // 同一关键字命中 2 条，open 高频 3 次后 search 排第一
func TestSearchEscapesLike(t *testing.T)    // 造 url 含 "100%"; 搜 "100%" 只命中它；搜 "_" 只命名字面含 _ 的
func TestSearchTagFilter(t *testing.T)      // --tag 过滤
func TestOpenIncrementsFreq(t *testing.T)   // open id → freq+1 且 last_accessed 更新
func TestOpenByQuery(t *testing.T)          // open "example" → 打开第一条匹配；未知 id → 错误 exit 1
func TestStats(t *testing.T)                // links/tags/top 计数正确
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/cli/ -run TestSearch|TestOpen|TestStats`
Expected: FAIL

- [ ] **Step 3: 实现**

store.Search/Get/Open/Stats + search/open/stats 命令。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/cli/ -run TestSearch|TestOpen|TestStats`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/store/store.go internal/model/link.go internal/cli/search.go internal/cli/open.go internal/cli/stats.go internal/cli/search_test.go
git commit -m "add search with freq-first ranking, open counting and stats"
```

### Task 8: TUI 交互输入（类 gum write / gum input）+ add 接入

**Files:**
- Create: `internal/tui/tui.go`、`internal/tui/tui_test.go`
- Modify: `internal/cli/add.go`（无文本且 TTY → 交互输入）、`internal/cli/root.go`（+`--input` flag on add）

**Interfaces:**
- Consumes: Task 5 add 的入库流程。
- Produces:
  - `func IsInteractive() bool` — `golang.org/x/term.IsTerminal(int(os.Stdin.Fd()))`（x/term 为标准库配套，列入依赖）。
  - `func PromptMultiline(title string) (string, error)` — bubbles textarea（多行，gum write 式），确认键 `ctrl+d` 或 `esc` 后回读文本。
  - `func PromptSingleLine(title string) (string, error)` — bubbles textinput（gum input 式），回车确认。
  - 两者用 `tea.NewProgram(model, tea.WithInput(r), tea.WithOutput(io.Discard))` 保持可注入输入以便测试。
  - `btab add`（无参数、stdin 非管道、TTY）→ PromptMultiline；`btab add --input` → PromptSingleLine；非 TTY 且无文本 → 沿用 Task 5 的 stderr 错误（exit 1）。

- [ ] **Step 1: 写失败测试 `internal/tui/tui_test.go`**

```go
func TestPromptSingleLine(t *testing.T) // 注入输入 "https://a.com\n" → 返回该文本（tea.WithInput 注入）
func TestPromptMultiline(t *testing.T)  // 注入 "https://a.com\nhttps://b.com\n" + 确认 → 返回两行文本
func TestNonInteractiveAdd(t *testing.T) // cli 测试：无 arg、非 TTY → exit 1 且 stderr 提示
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/tui/ && go test ./internal/cli/ -run TestNonInteractiveAdd`
Expected: FAIL

- [ ] **Step 3: 实现**

tui.go（bubbletea + bubbles）+ add.go 接入（args 为空 && 非管道 && IsInteractive() → Prompt*）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/tui/ && go test ./internal/cli/ -run TestNonInteractiveAdd`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/tui/tui.go internal/tui/tui_test.go internal/cli/add.go internal/cli/root.go
git commit -m "add gum-style interactive input (single-line and multiline) to add"
```

### Task 9: TUI 模糊选择器（类 gum filter）+ search/open/list 接入

**Files:**
- Create: `internal/tui/picker.go`、`internal/tui/picker_test.go`
- Modify: `internal/cli/search.go`、`internal/cli/open.go`、`internal/cli/list.go`

**Interfaces:**
- Consumes: Task 7 store.Search/List、Task 3 LinkWithTags、Task 8 IsInteractive。
- Produces:
  - `func FuzzyMatch(query string, candidates []string) []int` — 封装 `sahilm/fuzzy`，返回匹配下标（小写、子序列匹配、按相关度排序），可独立测试。
  - `func PickLinks(items []LinkWithTags) (LinkWithTags, error)` — 顶部 textinput + 列表（bubbles list），随输入调 FuzzyMatch 过滤，↑↓/j k 选择、回车返回选中项；同样 `tea.WithInput/WithOutput` 可注入测试。
  - `btab search`（无 query、TTY）→ PickLinks(全库) → 打印选中项；`btab open`（无 id、TTY）→ PickLinks → Open 选中项；`btab list -i` → PickLinks；非 TTY 无参数 → 沿用现有错误。

- [ ] **Step 1: 写失败测试 `internal/tui/picker_test.go`**

```go
func TestFuzzyMatch(t *testing.T) // candidates {"nginx 日志","go 手册","运维 nginx"}; query "ngx" → 命中 nginx 相关且排序相关度优先；大小写不敏感
func TestPickLinks(t *testing.T)  // 注入输入 "ngx" + enter → 返回列表第一个含 nginx 的项
func TestSearchNoQueryNonTTY(t *testing.T) // cli：search 无 query、非 TTY → exit 1
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/tui/ -run TestFuzzy|TestPick && go test ./internal/cli/ -run TestSearchNoQuery`
Expected: FAIL

- [ ] **Step 3: 实现**

picker.go（bubbletea + bubbles + sahilm/fuzzy）+ 三个命令接入。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/tui/ && go test ./internal/cli/`
Expected: PASS（全部核心测试）

- [ ] **Step 5: 提交**

```bash
git add internal/tui/picker.go internal/tui/picker_test.go internal/cli/search.go internal/cli/open.go internal/cli/list.go
git commit -m "add gum-style fuzzy picker for search/open/list"
```

---

## 收尾验证（全部通过才算本计划完成）

```bash
just format        # gofmt 无 diff
just vet           # go vet 无输出
just test          # go test ./... 全绿
just build         # 产出 bin/btab
just build-all     # 产出 dist/ 6 份多平台二进制（CGO=0）
./bin/btab --version
```

## 本计划范围外（后续计划）

- M3：LLM 提取与打标签（OpenAI 兼容客户端、自动降级、`--no-llm` 生效）
- M4：浏览器书签导入（chrome/firefox/safari/edge）
- M5：export、completion、goreleaser、README 完善
