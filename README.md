# browser-tab

> 随手复制一段内容，自动提取其中的链接（URL / 裸 IP / IP:端口），保存为随时可检索的「标签页库」。
> 支持离线正则提取与 LLM 智能提取、自动打标签，检索时**越常用的链接越靠前**。

[![Go Version](https://img.shields.io/badge/go-1.27+-blue)](https://go.dev/dl/)
[![License](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![Status](https://img.shields.io/badge/status-开发中-yellow)](docs/requirements.md)

## 特性

- 🔗 **随手粘贴即可入库**：`btab add "…"`，自动提取 `http://` `https://` `ftp://` 等 scheme，以及裸 IPv4、`IP:端口` 格式的链接
- ⚡ **双模式提取**：离线正则（快、确定性、零依赖）+ 可选 LLM 大模型（能识别正则漏掉的链接，顺带生成标题和标签）
- 🔍 **随时检索**：按 URL / 标题 / 标签 / 域名模糊搜索，结果按**使用频次优先**排序
- 🏷️ **自动打标签**：配置 LLM 后自动给链接打标签；也支持手动增删
- 🗄️ **SQLite 本地存储**：单文件数据库，数据归你所有，可备份可导出
- 📥 **书签导入**：一键导入 Chrome / Firefox / Safari / Edge 书签，与粘贴链接合并去重入库
- 🎨 **交互式 TUI**（charmbracelet）：`btab add` 粘贴体验类似 `gum write`/`gum input`；搜索/打开用模糊选择器，输入即过滤
- 🖥️ **多平台**：Linux / macOS / Windows（x64 + arm64），纯 Go 无 CGO，`just build-all` 一条命令交叉编译
- 📈 **频次加权**：经常打开/检索的链接永远排在最前
- 🛡️ **离线优先**：不配置 LLM 也能完整使用，LLM 故障自动降级为正则模式

## 安装到系统 PATH（just）

推荐用 `just` 一键安装，构建后把二进制放进系统 PATH 目录，全局可用：

```bash
# 自动探测当前平台（mac/linux/windows）
just install-os

# 或显式指定平台：mac | linux | windows
just install-os mac

# 或交互选择（just --choose 过滤显示 install-* 任务）
just --choose install-
```

- 安装位置：**自动选择「已在 PATH 中且可写」的目录**（安装前先确认目标，不盲目新建）——macOS 依次探测 `/opt/homebrew/bin` → `~/.local/bin` → `/usr/local/bin`；Linux 依次探测 `~/.local/bin` → `~/bin` → `/usr/local/bin`；Windows `%USERPROFILE%\.local\bin`（自动加入用户 PATH）。找不到可写目录会明确报错并给出建议（换目录 / sudo）。
- 已安装过会**检测旧版本并提示升级**，然后覆盖旧二进制；全新安装会提示「未检测到旧版本」。
- 安装目录可用 `BTAB_INSTALL_DIR` 环境变量覆盖（指定目录需可写，否则明确报错）。
- 跨平台任务会互相拦截：在 macOS 上运行 `just install-os linux` 会报「只能在 Linux 上运行」。

版本信息：`btab version` / `btab --version` 输出**版本号 + 构建时的短 commit + 构建时间**（由 just 构建时注入），例如：

```
btab 0.1.0-dev (commit: a6cedb9, built: 2026-12-23T12:02:40Z)
```

## 快速开始

```bash
# 构建
go build -o btab ./cmd/btab

# 初始化数据库（首次运行也会自动建库）
btab init

# 粘贴一段内容并入库
btab add "看这篇 https://example.com/post/1 和 ftp://files.host/share，服务在 10.0.0.5:8080"
# → 入库 3 条链接：example.com/post/1、files.host/share、10.0.0.5:8080

# 只提取不保存（干跑）
btab extract --json "10.0.0.5:8080 https://example.com"

# 检索（fzf 式模糊：空格分词、非连续子序列、按匹配度排序）
btab search nginx
btab search "a b"   # 命中 http://asffsb.com（含 a…b）

# 打开链接（浏览器打开，使用频次 +1）
btab open 12

# 查看全部
btab list --sort freq

# 手动打标签
btab tag 12 add 运维 文档

# 导入浏览器书签（自动探测默认位置，也可指定文件）
btab import chrome
btab import firefox ~/.mozilla/firefox/xxxx.default/places.sqlite

# 交互式 TUI（终端下）：输入实时回显，类似 gum write 粘贴入库；单行类似 gum input
btab add             # 多行编辑器：Ctrl+D 或 Esc 确认
btab add --input     # 单行输入：回车确认

# 交互式模糊搜索：输入即过滤，回车打开（Ctrl+C 退出）
btab search
btab open
```

也可以从 stdin 读取内容，方便配合剪贴板：

```bash
pbpaste | btab add -
```

## 配置 LLM（可选）

不配置也能用全部核心功能；配置后自动启用 LLM 提取与打标签。

```bash
export BTAB_LLM_API_KEY="sk-xxx"                    # 留空则禁用 LLM
export BTAB_LLM_BASE_URL="https://api.deepseek.com/v1"   # OpenAI 兼容端点
export BTAB_LLM_MODEL="deepseek-chat"               # 或用 gpt-4o-mini / ollama 模型
export BTAB_LLM_TIMEOUT="30s"                       # 可选，默认 30s
```

- 兼容一切 **OpenAI 兼容**端点：OpenAI / DeepSeek / Moonshot / Ollama(`http://localhost:11434/v1`) 等，不绑定具体实现。
- **隐私提醒**：首次成功使用 LLM 时（每个数据库一次）在 stderr 打印提示，告知内容将发送到配置的端点；`btab extract` 干跑每次使用都会提示。介意隐私可随时用 `--no-llm` 强制离线。
- **自动降级**：LLM 超时 / 5xx / 返回无法解析时，自动退回离线正则模式并在 stderr 提示「LLM 不可用」，核心流程永不中断。
- 唯一新增的 LLM 行为：无 scheme 的裸域名（如 `example.com/path`）在 LLM 模式下会被识别并默认补 `https://`；离线正则模式不提取裸域名。
- LLM 自动打标签：每链接最多 5 个，小写、去空、去重。

### 配置优先级

所有配置统一遵循 **命令传参 > 环境变量 > 配置文件 > 默认值**：

1. 命令行参数（如 `--no-llm`、`--db`）
2. 环境变量（如 `BTAB_LLM_API_KEY`）
3. 配置文件 `~/.config/btab/config.toml`（可选，键名与 env 一致）
4. 内置默认值

`btab config show` 可查看最终生效配置（不打印 Key）。
- 配置文件路径遵循 **XDG 约定**（与 yazi / bat / fd / lsd 等主流工具一致）：
  Linux/macOS 为 `$XDG_CONFIG_HOME/btab/config.toml`（默认 `~/.config/btab/config.toml`），
  Windows 为 `%APPDATA%\btab\config.toml`；可用 `BTAB_CONFIG` 或 `--config` 覆盖。
- **获取样例配置**：`btab config sample` 打印带注释的完整样例（可直接重定向保存），
  `btab config init [路径]` 写入默认位置（已存在需 `--force`），`btab config path` 打印当前路径。
- ⚠️ LLM 模式会把**粘贴的内容**发送到上述端点，介意隐私时用 `btab add --no-llm "…"` 强制离线。
- LLM 调用失败会自动降级为正则模式，核心流程不会中断。

## 命令参考

| 命令 | 说明 |
|---|---|
| `btab add [text\|-]` | 提取链接并入库（`--no-llm` `--tag t` `--title` `--note`）；无参数进入多行交互（Ctrl+D/Esc 确认），`--input` 单行交互（回车确认） |
| `btab extract [text\|-]` | 只提取不写库，调试规则用（`--no-llm` `--json`） |
| `btab search [query]` | 检索（`--tag` `--limit` `--json`）；**fzf 式多关键词模糊匹配**（空格分词、非连续子序列、按匹配度排序，`btab search a b` 能命中 `asffsb.com`）；无参数或 `-i` 进入模糊选择器 |
| `btab list` | 全部列出（`--tag` `--sort freq\|recent\|alpha` `--json`）；`-i` 进入模糊选择器 |
| `btab open [id\|query]` | 打开链接（浏览器）并累计使用频次；id 精确、关键字模糊（同 search 的 fzf 式匹配，取最佳命中）；无参数或 `-i` 先模糊选择 |
| `btab tag <id> add\|rm <tag…>` | 管理标签 |
| `btab rm <ids…>` | 删除链接（`--yes`） |
| `btab stats` | 库统计概览（总数、标签数、Top 高频） |
| `btab init` | 初始化数据库 |
| `btab export <path>` | 导出全部链接为 JSON/CSV（`--format json\|csv`，默认 json；已存在需 `--force`） |
| `btab import <browser> [path]` | 导入书签：`chrome`/`edge`/`firefox`/`safari`，自动探测默认位置或指定路径（`--dry-run` 只预览不写库）；与手动粘贴去重合并，`manual` 来源优先保留 |
| `btab config show` | 查看生效配置（不打印 Key） |
| `btab config sample` | 打印配置样例（含注释，可重定向保存） |
| `btab config init [路径]` | 写入配置样例到默认/指定路径（已存在需 `--force`） |
| `btab config path` | 打印配置文件路径 |
| `btab completion bash\|zsh\|fish\|powershell` | 生成 shell 补全脚本（输出重定向到 `~/.bashrc` 等） |
| `btab version` | 打印版本号（含构建 commit 与时间）；`--version` 等同 |

所有命令支持 `--help`。错误输出到 stderr，正常输出到 stdout；`--json` 提供稳定字段供脚本消费。

## 数据存储

| 平台 | 默认路径 |
|---|---|
| Linux / macOS | `~/.local/share/btab/btab.db`（尊重 `XDG_DATA_HOME`） |
| Windows | `%APPDATA%\btab\btab.db` |

可用 `--db` 或环境变量 `BTAB_DB` 覆盖。数据库为单个 SQLite 文件，直接复制即可备份。

配置文件（可选）：`~/.config/btab/config.toml`，键名与环境变量一致，优先级低于命令行参数和环境变量。

## 项目结构

```
browser-tab/
├── cmd/btab/main.go          # 入口
├── internal/
│   ├── cli/                  # cobra 命令（add/search/list/open/tag/rm/stats/extract）
│   ├── extract/              # 正则提取器（URL / 裸 IP / IP:端口，去重与后处理）
│   ├── llm/                  # OpenAI 兼容客户端、JSON 解析容错、降级
│   ├── store/                # SQLite 建表、CRUD、检索排序
│   ├── tui/                  # bubbletea 交互：输入编辑器、模糊选择器
│   └── model/                # 数据模型
├── docs/requirements.md      # 需求文档（含技术方案与验收标准）
├── docs/sqlite-schema.md     # SQLite 表结构设计（DDL / 索引 / 检索）
├── README.md
└── justfile                  # 开发任务
```

## 开发

工程任务统一在 `justfile` 中配置：

```bash
just format        # gofmt 格式化 + go mod tidy
just vet           # go vet ./...
just test          # go test ./...
just build         # 构建本平台 bin/btab
just build-all     # 交叉编译 mac/linux/windows × amd64/arm64 到 dist/
just run           # go run ./cmd/btab
```

```bash
# 本地构建
just build

# 交叉编译（无需 C 工具链：modernc 纯 Go SQLite）
just build-all
ls dist/            # btab-darwin-amd64 / btab-linux-arm64 / btab-windows-amd64.exe ...

# 测试
just test           # go test ./...
```

换行约定：仓库统一 LF（见 `.gitattributes`）；程序读入内容统一剥离 `\r`（兼容 Windows 粘贴的 CRLF），输出统一 `\n`；路径用 Go `filepath`，不硬编码分隔符，三平台行为一致。

需求与设计评审见 `docs/requirements.md`。

## Roadmap

- [x] 需求文档与 CLI 设计（见 `docs/requirements.md`）
- [ ] M0 项目骨架：cobra 命令框架 + viper 配置链 + 建库 + justfile 工程任务
- [ ] M1 正则提取入库：add / extract / list / rm / 去重；TUI 交互输入（类 gum write/input）
- [ ] M2 检索与频次：search / open / stats / 排序 / `--json`；TUI 模糊选择器（类 gum filter）
- [ ] M3 LLM 提取与打标签：OpenAI 兼容客户端、自动降级
- [ ] M4 书签导入：Chrome/Firefox/Safari/Edge、`--dry-run`
- [ ] M5 打磨：测试补全、completion、export、多平台发布（goreleaser）

## License

[MIT](LICENSE)
