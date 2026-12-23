# browser-tab 第二实施计划（M3 LLM + M4 书签导入 + M5 打磨）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在第一计划（核心 CLI + TUI，已 COMPLETE）之上补齐三块：LLM 提取/打标签/自动降级（M3）、Chrome/Edge/Firefox/Safari 书签导入（M4）、export/completion 与收尾（M5）。

**Architecture:** 新增 `internal/llm` 用 `net/http` 直调 OpenAI 兼容 `/chat/completions`（无 SDK），容错 JSON 解析 + 失败自动降级正则；LLM 链路专属的宽松 URL 规范化 `extract.NormalizeLoose`（补 `https://`，正则链路不动）；新增 `internal/bookmark` 纯函数解析四种书签格式 + 平台探测路径；`internal/cli/import.go` 复用 store 的 UPSERT 去重与 origin 标记。所有 LLM 依赖测试用 `httptest`，书签用内存 fixture，绝不真联网/真读用户库。

**Tech Stack:** Go 1.27+ / cobra / viper / modernc.org/sqlite / **howett.net/plist**（Safari 书签，纯 Go 无 CGO） / 标准库 `net/http`、`encoding/json`、`encoding/csv`

**Spec:**
- `docs/requirements.md`：FR-2（双模式+降级）、FR-3（export）、FR-6（自动标签）、FR-8（LLM 配置+隐私提醒）、FR-9（书签导入）、FR-10（completion）
- `docs/sqlite-schema.md`：`links.origin`、`meta` 表、UPSERT（§3-§4，已含 import 合并语义）

## Global Constraints

第一计划全部约束继续生效（Go ≥ 1.27 / module `browser-tab` / 入口 `cmd/btab/main.go`；无 CGO；路径 `filepath`；输入剥 `\r` 输出 `\n`；错误→stderr、结果→stdout；`--json` 字段稳定；TDD 每 Task 一个 commit；时间戳 TEXT UTC；依赖白名单）。本计划新增/修订：

- **依赖白名单扩展（仅此一项）**：`howett.net/plist`（纯 Go、无 CGO）用于解析 Safari `Bookmarks.plist`（二进制 plist）。其余新增只用标准库。
- LLM 客户端 = `net/http` 直调 `{base_url}/chat/completions`，OpenAI 兼容；不引入任何官方 SDK。
- LLM 模式判定：`BTAB_LLM_API_KEY` 非空 **且** 无 `--no-llm` 时启用；未配置 → 纯正则，全流程离线（FR-2/验收 2）。
- 隐私提醒（FR-8）持久化于 `meta` 表 `llm_notice_shown` 键，首次 LLM 用时打印一次到 stderr。
- 无 scheme 域名（`example.com/path`）只在 **LLM 链路** 强提取并默认补 `https://`（`extract.NormalizeLoose`）；正则链路维持不提取（Review Focus 3 of 核心计划）。`1.5 版本` 之类的正文仍不得被提取。
- LLM 标签归一：每链接最多 5 个；小写、去首尾空白、去空、去重（顺序保留）；不污染 tags 表。
- 书签 origin 取值：`import:chrome` / `import:edge` / `import:firefox` / `import:safari`；UPSERT 已保证「manual 优先、书签只填充非 manual」与去重（schema §4.2）。
- `extractions` 记录：add/extract 成功 LLM → `mode="llm"`、降级 → `mode="regex"`；import → `source="import:<browser>"`、`mode="bookmark"`。
- 测试隔离：LLM 相关测试用 `t.Setenv("BTAB_LLM_API_KEY", ...)`；**现有非 LLM cli 测试全部改为先清 BTAB_LLM_* 环境变量**（复用 config_test 的 `clearBTABEnv` 模式），防开发者 shell 里配了 LLM 导致测试联网。

## Review Focus

以下输入类/失败模式不会由任何单一需求用例覆盖，但真实用户会撞上；每一条已在对应 Task 的测试中钉死：

1. **LLM 返回垃圾输出**（markdown 代码块包裹、裸数组、多余字段、纯文本）→ 容错解析；彻底失败（超时/5xx/解析失败）→ 静默降级正则 + stderr 提示「LLM 不可用，已用正则模式」，**核心流程永不中断**。→ M3 Task 1 解析测试 + Task 3 降级测试。
2. **LLM 返回无 scheme 域名**（`example.com/path`）→ 按 `https://` 补齐规范化入库，浏览器可打开；但 `1.5 版本` 等正文不得被当作域名。→ M3 Task 2 `NormalizeLoose` 测试。
3. **LLM 标签大写/重复/空/过多** → 小写去重、每链接最多 5 个、空标签丢弃，不污染 tags 表。→ M3 Task 3 测试。
4. **书签里混着无效条目**（无 URL、`chrome://` 等非白名单 scheme、URL 解析失败）→ 跳过并计数，不整批失败；空书签文件 → 输出 0 条、exit 0。→ M4 Task A 测试。
5. **导入的书签 URL 已在库中**（用户之前手动存过）→ UPSERT 只累加 seen、不覆盖 manual origin（schema §4.2 已有语义，import 走同一 UpsertLink 验证）。→ M4 Task A 测试。
6. **export 覆盖已有文件 / CSV 特殊字符** → 已存在时拒绝覆盖（需 `--force`）；CSV 用 `encoding/csv` 转义逗号/引号/换行，可无损读回。→ M5 export 测试。

---

### Task 1: LLM 客户端与容错 JSON 解析（`internal/llm`）

**Files:**
- Create: `internal/llm/llm.go`、`internal/llm/llm_test.go`
- Modify: `internal/model/link.go`（追加 LLM 结果类型）

**Interfaces:**
- Consumes: —（本 Task 不碰 cli/store）
- Produces:
  - `type LLMLink struct { URL string; Title string; Tags []string; Note string }` json tag：`url,title,tags,note`（放 `internal/model`）
  - `type LLMResponse struct { Links []LLMLink }` json tag：`links`
  - `func New(baseURL, apiKey, model string, timeout time.Duration) *Client` — `Client{BaseURL, APIKey, Model string; Timeout time.Duration; HTTP *http.Client}`，`HTTP` 可注入（测试用 httptest）。
  - `func Enabled(apiKey string, noLLM bool) bool` — `apiKey != "" && !noLLM`
  - `func (c *Client) ExtractLinks(ctx context.Context, text string) (LLMResponse, error)` — POST `{BaseURL}/chat/completions`；任何 HTTP/超时/解析失败返回 error（由调用方降级）。
  - `func ParseJSON(data []byte) (LLMResponse, error)` — 容错解析（见下）。

- [ ] **Step 1: 写失败测试 `internal/llm/llm_test.go`**（用 `httptest.NewServer`，断言请求路径/方法/`Authorization: Bearer`/body 含 model 与 text）

```go
func TestExtractLinksSuccess(t *testing.T) { /* 服务端返回 {"links":[{"url":"https://a.com","title":"A","tags":["x","y"],"note":"n"}]} → 断言解析结果 */ }
func TestParseJSONFenced(t *testing.T)       { /* ```json\n{"links":[...]}\n``` → 解析成功 */ }
func TestParseJSONBareArray(t *testing.T)    { /* [{"url":"..."}]（无 links 包裹）→ 解析成功 */ }
func TestParseJSONExtraFields(t *testing.T)  { /* 多余字段 + 个别字段缺失 → 容忍，缺失给零值 */ }
func TestParseJSONEmptyTagsDropped(t *testing.T) { /* Tags ["", " a "] 中空串与空白被剔除（" a " 保留原样，归一在 Task 3） */ }
func TestParseJSONGarbage(t *testing.T)      { /* "hello" / 纯 HTML → error */ }
func TestExtractLinksServerError(t *testing.T){ /* 服务端 500 → err != nil */ }
func TestEnabled(t *testing.T)               { /* ("", false)=false; ("k", true)=false; ("k", false)=true */ }
```

- [ ] **Step 2: 运行确认失败**（`go test ./internal/llm/` → 编译失败/undefined）

- [ ] **Step 3: 实现 `internal/model/link.go` 追加类型 + `internal/llm/llm.go`**

请求体：`{model, messages:[{role:system,content:<固定提示词>},{role:user,content:text}], temperature:0, response_format:{type:"json_object"}}`。固定 system 提示词（中文，逐字使用）：

> 你是链接提取助手。从给定文本中提取所有链接，包括带 scheme 的 URL（http/https/ftp/ws 等）、裸 IPv4、IP:端口、以及没有 scheme 的域名如 example.com/path。为每条链接给出标题与 2-5 个简短标签。只输出一个 JSON 对象，不要 markdown 代码块，不要任何额外文字。格式：{"links":[{"url":"...","title":"...","tags":["..."],"note":""}]}

`ParseJSON` 算法：去首尾空白 → 若被 ` ```json `…` ``` ` 或 ` ``` ` 围栏包裹则剥离 → 找到第一个 `[` 或 `{` 与最后一个配对符，切片 → 若首字符为 `[` 尝试 `[]LLMLink`、为 `{` 尝试 `{Links}`，两次都失败才返回 error → 每条 link 丢弃空串 tag（其余原样留给 Task 3 归一）。

- [ ] **Step 4: 运行确认通过**（`go test ./internal/llm/ ./internal/model/` → PASS）

- [ ] **Step 5: Commit**（`git add internal/llm internal/model/link.go; git commit -m "add OpenAI-compatible LLM client with tolerant JSON parsing"`）

---

### Task 2: LLM 链路宽松 URL 规范化（`extract.NormalizeLoose`）

**Files:**
- Modify: `internal/extract/extract.go`、`internal/extract/extract_test.go`

**Interfaces:**
- Consumes: `extract.Extract` / `extract.Normalize` / `parseSchemeURL`（现有，Task 4 of 核心计划）
- Produces:
  - `func NormalizeLoose(raw string) (Extracted, error)` — 与 `Normalize` 相同签名；差别：无 scheme 的域名形态（含路径/查询/片段）先补 `https://` 再解析。**只供 LLM 链路调用**，正则链路继续用 `Extract`。

- [ ] **Step 1: 写失败测试（追加到 `internal/extract/extract_test.go`）**

```go
func TestNormalizeLooseSchemeURL(t *testing.T)      /* "http://Example.COM:80/x/" → scheme http、host example.com、port 0、path /x */
func TestNormalizeLooseBareIPPort(t *testing.T)     /* "10.0.0.5:8080" → http://10.0.0.5:8080 */
func TestNormalizeLooseBareDomain(t *testing.T)     /* "example.com/path" → https://example.com/path */
func TestNormalizeLooseDomainKeepsQueryFragment(t *testing.T) /* "example.com/p?q=1#f" → https://example.com/p?q=1#f */
func TestNormalizeLooseTrimsPunct(t *testing.T)     /* "（https://a.com，）" 成对标点剥离 */
func TestNormalizeLooseNotDomain(t *testing.T)      /* "1.5 版本"、"hello world"、"" → error */
```

- [ ] **Step 2: 运行确认失败**

- [ ] **Step 3: 实现 `NormalizeLoose`** — 去首尾空白与 `trailingPunct`；先走 `Normalize`（带 scheme / 裸 IP 直接命中）；失败则拼 `https://` 前缀再走 `parseSchemeURL`，且要求 `u.Hostname()` 非空（域名/IP 才有），否则 error。注意 `1.5 版本` 含空格，`url.Parse` 直接失败即 error。

- [ ] **Step 4: 运行确认通过**

- [ ] **Step 5: Commit**（`git commit -m "add NormalizeLoose for LLM-only scheme-less domain extraction"`）

---

### Task 3: add/extract 接入 LLM + 降级 + 标签归一 + 隐私提醒

**Files:**
- Modify: `internal/cli/add.go`、`internal/cli/extract.go`、`internal/cli/tag.go`（加 `normalizeTags`）、`internal/cli/add_test.go`、`internal/cli/extract_test.go`、`internal/store/store.go`（加 meta 读写）

**Interfaces:**
- Consumes: `llm.New/Enabled/ExtractLinks`（Task 1）、`extract.NormalizeLoose`（Task 2）、现有 `UpsertLink/AddTags/RecordExtraction/loadConfig`
- Produces:
  - `func (s *Store) GetMeta(key string) (string, error)` — 无该行返回 `("", nil)`
  - `func (s *Store) SetMeta(key, value string) error` — `INSERT ... ON CONFLICT(key) DO UPDATE SET value=excluded.value`
  - `func normalizeTags(names []string) []string`（`internal/cli/tag.go`）— 逐个 `strings.ToLower(strings.TrimSpace)`、丢空、去重（保序）、上限 5 个

- [ ] **Step 1: 写失败测试**。先给 `add_test.go` 加环境隔离 helper：`clearBTABEnv(t)`（复刻 config_test 模式，覆盖 `BTAB_LLM_BASE_URL/API_KEY/MODEL/TIMEOUT`），**并在现有全部 add/extract cli 测试开头调用**（防开发者环境 LLM 泄漏联网）。新测试：

```go
func TestAddLLMTitleAndTags(t *testing.T)      /* httptest 返回 {"links":[{url:"https://a.com",title:"T",tags:["x"]}]}；t.Setenv BTAB_LLM_API_KEY=test、BASE_URL=server.URL → add 后 Get(id)：Title=="T"、Tags==["x"]；Stats().Extractions 增加且 mode=="llm" */
func TestAddLLMDegradeToRegex(t *testing.T)    /* 服务端 500 → stderr 含 "LLM 不可用，已用正则模式"；文本中的 https://b.com 仍入库；extractions mode=="regex"；无 error */
func TestAddLLMTagNormalization(t *testing.T)  /* LLM 返回 Tags ["Ops","ops",""," a ","B","C","D","E"] → 入库标签 == ["ops","a","b","c","d"]（≤5、小写、去空去重、保序） */
func TestAddLLMNoticePrintedOnce(t *testing.T) /* 连续两次 add（两次都走 LLM）：第一次 stderr 含隐私提醒，第二次不含 */
func TestAddLLMSchemeLessDomain(t *testing.T)  /* LLM 返回 url:"example.com/path" → 入库 https://example.com/path */
func TestAddOfflineNoLLM(t *testing.T)         /* BTAB_LLM_API_KEY="" → httptest 计数器保持 0（零网络调用），正则入库 */
func TestExtractLLMJSON(t *testing.T)          /* extract --json + LLM → stdout JSON 数组含 title 与 tags 字段 */
```

- [ ] **Step 2: 运行确认失败**

- [ ] **Step 3: 实现**（`store.go` 加 `GetMeta/SetMeta`；`tag.go` 加 `normalizeTags`；`add.go`/`extract.go` 接入）：

add 流程（钉死）：解析文本 → `cfg := loadConfig(cmd)` → 若 `llm.Enabled(cfg.LLMAPIKey, cfg.NoLLM)`：`resp, err := client.ExtractLinks(...)`；`err == nil && len(resp.Links) > 0` → `mode="llm"`、按 `resp.Links` 逐条 `NormalizeLoose`（失败跳过计数）构造 `model.Link{URL, RawURL, Scheme, Host, Port, Title, Note}`，`UpsertLink` 后 `AddTags(id, normalizeTags(item.Tags))`，隐私提醒检查 `GetMeta("llm_notice_shown")`；否则 → stderr 打「LLM 不可用，已用正则模式」、`mode="regex"`、走现有 `extract.Extract` 循环。收尾 `RecordExtraction{Source:"add", Mode:mode, ...}` 与现有入库摘要。`extractCmd` 同样接入（`--no-llm` flag 补上），LLM 成功时 `--json` 输出 `[]model.LinkWithTags`、表格输出 `url (title) [t1,t2]`；降级输出与现状一致。

- [ ] **Step 4: 运行确认通过**（`go test ./internal/...` 全绿；现有 add/extract 测试不受影响）

- [ ] **Step 5: Commit**（`git commit -m "wire LLM extraction with regex fallback, tag normalization and one-time privacy notice into add/extract"`）

---

### Task 4: 书签导入框架 + Chrome/Edge JSON

**Files:**
- Create: `internal/bookmark/bookmark.go`、`internal/bookmark/bookmark_test.go`、`internal/cli/import.go`、`internal/cli/import_test.go`

**Interfaces:**
- Consumes: `extract.Normalize`、`store.UpsertLink/RecordExtraction`
- Produces:
  - `type Bookmark struct { URL, Title string }`
  - `func ParseChrome(data []byte) ([]Bookmark, error)` — Chrome/Edge 共用（两者 `Bookmarks` JSON 结构一致）
  - `func DetectChromePath() string`、`func DetectEdgePath() string` — 探测默认书签文件路径，找不到返回 `""`
  - `func storeBookmarks(cmd *cobra.Command, browser string, bs []Bookmark, dryRun bool) (newly, updated, skipped int, err error)` — 供 M4 Task 5 复用；`dryRun` 时只数不写
  - `btab import chrome|edge [path] [--dry-run]`

- [ ] **Step 1: 写失败测试**

```go
// bookmark_test.go
func TestParseChrome(t *testing.T)          /* fixture：roots.bookmark_bar → folder(folder2) → url；url 节点取 url+name；folder 递归；顺序保持 */
func TestParseChromeEmpty(t *testing.T)     /* {"roots":{...无 url}} → 空切片，无 error */
// import_test.go（seedLinks/openTemp 复用现有测试基建）
func TestImportChromeDryRun(t *testing.T)         /* --dry-run → CountLinks 不变；stdout 含 "将导入 2 条" */
func TestImportChromeStoresOriginAndTitle(t *testing.T) /* 导入后 Get(id).Origin=="import:chrome"、Title==书签名 */
func TestImportChromeDedupKeepsManual(t *testing.T)     /* 预置 manual 链接同 URL → seen+1、Origin 仍 "manual"、无重复行 */
func TestImportChromeSkipsBadURLs(t *testing.T)         /* "chrome://version"、"" URL → 跳过计数，其余照常导入 */
```

- [ ] **Step 2: 运行确认失败**

- [ ] **Step 3: 实现** — `ParseChrome`：JSON 反序列化到 `roots.bookmark_bar / other / synced` 各自的 `children`；节点 `{Type, Name, URL string; Children []node}`；`Type=="url"` → 收录，`Type=="folder"` → 递归；同批 URL 去重（首个保留）。`DetectChromePath`/`DetectEdgePath`：按 GOOS 拼 `Default/Bookmarks` 路径（linux `$XDG_CONFIG_HOME/google-chrome`、darwin `~/Library/Application Support/Google/Chrome`、windows `%LOCALAPPDATA%\Google\Chrome\User Data`；Edge 同理换 `Microsoft/Edge`），文件存在才返回。`import.go`：browser 参数映射 chrome/edge；无 path 时探测，探测失败报错含提示；读取 → `ParseChrome` → `storeBookmarks`（每条 `extract.Normalize(Bookmark.URL)` 失败 → skip；成功 → `UpsertLink{..., Origin:"import:"+browser, Title:Bookmark.Title}`）；`RecordExtraction{Source:"import:"+browser, Mode:"bookmark"}`；摘要「导入 n 条，其中新增 x 条 / 更新 y 条（跳过 s 条无效）」；`--dry-run` 只打印「将导入 n 条」。

- [ ] **Step 4: 运行确认通过**（`go test ./internal/bookmark/ ./internal/cli/`）

- [ ] **Step 5: Commit**（`git commit -m "add browser bookmark import framework with Chrome/Edge JSON parsing and dry-run"`）

---

### Task 5: Firefox `places.sqlite` + Safari `Bookmarks.plist`

**Files:**
- Modify: `internal/bookmark/bookmark.go`、`internal/bookmark/bookmark_test.go`、`internal/cli/import.go`、`internal/cli/import_test.go`

**Interfaces:**
- Consumes: `storeBookmarks`（Task 4）、`howett.net/plist`
- Produces:
  - `func ParseFirefox(dbPath string) ([]Bookmark, error)`
  - `func ParseSafari(data []byte) ([]Bookmark, error)`
  - `func DetectFirefoxPath() string`、`func DetectSafariPath() string`
  - `btab import firefox|safari [path] [--dry-run]`

- [ ] **Step 1: 写失败测试**（`go get howett.net/plist`；Firefox fixture 用 modernc 在测试里建真实 `places.sqlite`）

```go
// bookmark_test.go
func TestParseFirefox(t *testing.T)  /* 测试内建库：moz_places(id,url,title)+moz_bookmarks(id,fk,type,title)，含 type=1 书签若干与 type=2 文件夹 → 只回书签，title NULL → "" */
func TestParseFirefoxEmpty(t *testing.T) /* 无书签 → 空切片 */
func TestParseSafari(t *testing.T)   /* XML plist fixture：WebBookmarkTypeList 嵌套 + 两个 WebBookmarkTypeLeaf → URLString+Title，递归 */
// import_test.go
func TestImportFirefoxStores(t *testing.T)   /* 导入 → Origin=="import:firefox"、Title 正确 */
func TestImportSafariSkipsInvalid(t *testing.T) /* leaf 缺 URLString → 跳过计数 */
```

- [ ] **Step 2: 运行确认失败**

- [ ] **Step 3: 实现** — `ParseFirefox`：`sql.Open("sqlite", "file:"+dbPath+"?mode=ro")`（modernc），执行固定 SQL：

```sql
SELECT p.url, COALESCE(b.title, '') FROM moz_bookmarks b
JOIN moz_places p ON p.id = b.fk
WHERE b.type = 1 AND b.fk IS NOT NULL
```

`ParseSafari`：plist 反序列化到 `{Children []safariNode; WebBookmarkType, URLString, Title string}`，`WebBookmarkType=="WebBookmarkTypeLeaf"` → 收录、`"WebBookmarkTypeList"` → 递归 Children。`DetectFirefoxPath`：读 `profiles.ini` 找含 `Path=` 的默认 profile，存在 `places.sqlite` 则返回；`DetectSafariPath`：darwin `~/Library/Safari/Bookmarks.plist`。`import.go` 注册 firefox（读文件→`ParseFirefox`，路径即 db）与 safari，复用 `storeBookmarks`。

- [ ] **Step 4: 运行确认通过**（`go test ./internal/bookmark/ ./internal/cli/`；`go vet ./...`、`gofmt -l .`）

- [ ] **Step 5: Commit**（`git commit -m "add Firefox places.sqlite and Safari plist bookmark import"`）

---

### Task 6: `btab export`（JSON/CSV）

**Files:**
- Create: `internal/cli/export.go`、`internal/cli/export_test.go`

**Interfaces:**
- Consumes: `store.List(sort, tag)`（sort 传 "" 取默认全量顺序）
- Produces: `btab export <path> [--format json|csv] [--force]`

- [ ] **Step 1: 写失败测试**

```go
func TestExportJSON(t *testing.T)             /* 导出后读文件：含稳定字段 "url"、"freq"（[]model.LinkWithTags 序列化） */
func TestExportCSVRoundTrip(t *testing.T)     /* 预置 title 含 "a,b"、"say \"hi\""、换行的链接 → 用 encoding/csv 读回，字段无损 */
func TestExportRefusesOverwrite(t *testing.T) /* 目标文件已存在且无 --force → error 含 "已存在" */
func TestExportForceOverwrites(t *testing.T)  /* --force → 覆盖成功 */
```

- [ ] **Step 2: 运行确认失败**

- [ ] **Step 3: 实现** — `--format` 默认 `json`（非法值报错）；JSON：`json.MarshalIndent([]model.LinkWithTags)`；CSV：`encoding/csv.Writer`，表头固定列 `id,url,raw_url,scheme,host,port,title,note,freq,seen_count,origin,first_seen_at,last_seen_at,last_accessed_at,created_at,updated_at,tags`（tags 以 `;` 连接）；目标存在且无 `--force` → error「文件已存在，使用 --force 覆盖」。写文件用 `os.WriteFile`（0644），写完返回「已导出 n 条到 <path>」。

- [ ] **Step 4: 运行确认通过**

- [ ] **Step 5: Commit**（`git commit -m "add export command with JSON and CSV output"`）

---

### Task 7: 补全 completion（cobra 内置）

**Files:**
- Modify: `internal/cli/root.go`、`internal/cli/root_test.go`

**Interfaces:**
- Consumes: —
- Produces: `btab completion bash|zsh|fish|powershell`（cobra 自动注册；若 root 未启用则设 `root.CompletionOptions`）

- [ ] **Step 1: 写失败测试**（追加 `root_test.go`）

```go
func TestCompletionBash(t *testing.T) /* SetArgs("completion","bash") → 无 error，输出含 "btab"（或 "__complete"） */
func TestCompletionFish(t *testing.T) /* 同上，输出含 "complete" 补全指令 */
```

- [ ] **Step 2: 运行确认失败**（若 cobra 已自动注册则此步即 PASS，直接跳过实现；记录到 ledger）

- [ ] **Step 3: 实现** — 需要时在 `NewRootCmd()` 里确保 `CompletionOptions.DisableDefaultCmd == false`（cobra 默认即注册 completion 子命令）。

- [ ] **Step 4: 运行确认通过**（`go test ./internal/cli/`；手动 `go run ./cmd/btab completion bash | head -3` 冒烟）

- [ ] **Step 5: Commit**（`git commit -m "enable shell completion command"`）

---

## 收尾验证（plan 完成后统一执行）

1. `just format vet test build build-all` 全绿；`dist/` 六份跨平台二进制重建。
2. 离线冒烟：`./bin/btab --db /tmp/m3.db add "https://example.com ftp://files.host/share 10.0.0.5:8080"`、`search/stats/export` 正常；`BTAB_LLM_API_KEY` 空时零网络。
3. LLM 冒烟（可选，若本机配了兼容端点）：`BTAB_LLM_*` 下 add 出标题/标签；或临时指向本地 404 端口验证降级提示。
4. 书签冒烟：`./bin/btab import chrome <fixture.json> --dry-run` 与正式导入；重复导入 seen 累加。
5. 更新 `README.md`：命令表补 `import/export/completion`，新增 LLM 配置节（四 env + `--no-llm` + 隐私提醒说明）。
6. `git status` 干净；ledger（`.superpowers/sdd/2026-12-23-browser-tab-m3-m5/progress.md`）记录各 Task 完成与全部 Ruling。

## Self-Review（已执行）

- **Spec 覆盖**：FR-2（Task 1/3）✓ FR-3 export（Task 6）✓ FR-6 自动标签（Task 3）✓ FR-8 LLM 配置+隐私提醒（Task 1/3）✓ FR-9 四浏览器导入+dry-run+origin（Task 4/5）✓ FR-10 completion（Task 7）✓ 验收 2/3/7（离线、降级、导入去重）✓。goreleaser 为 requirements 明示 P2 遗留项，本计划不含（README 记"后续发布用"）。
- **类型一致性**：`NormalizeLoose` 签名与 `Normalize` 对齐；`storeBookmarks` 在 Task 4 定义、Task 5 复用；`llm.New`/`Enabled` 参数顺序在 Task 1 定义、Task 3 消费一致；`GetMeta` 缺席返回 `("", nil)` 语义 Task 3 使用处一致。
- **Review Focus**：6 条全部映射到 Task（1→T1/T3，2→T2，3→T3，4→T4，5→T4，6→T6），测试名已钉死。
- **比例**：计划含少量必需钉死的算法（提示词、SQL、JSON 形状），未逐行抄实现。
