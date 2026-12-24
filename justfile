# https://just.systems

set shell := ["bash", "-uc"]

# ── 构建元信息 ─────────────────────────────────────
# 通过 -ldflags 注入 btab 的 version/commit/构建时间；
# `btab version` 与 `btab --version` 会显示这些信息。
version := env_var_or_default('BTAB_VERSION', '0.1.0-dev')
git_short_hash := `git rev-parse --short HEAD`
build_time := `date +"%Y-%m-%d %H:%M:%S"`
# The value contains spaces, so the whole -X definition is single-quoted for
# the linker's own flag splitting ("-ldflags" is re-split by cmd/go).
ldflags := '-X browser-tab/internal/cli.Version=' + version + ' -X browser-tab/internal/cli.BuildCommit=' + git_short_hash + " -X 'browser-tab/internal/cli.BuildTime=" + build_time + "'"

# 默认：格式化 → 测试 → 构建
default:
    just format
    just test
    just build

# ── 代码质量 ─────────────────────────────────────────

# gofmt 格式化 + 整理依赖
format:
    gofmt -w .
    go mod tidy

# go vet 静态检查
vet:
    go vet ./...

# 单元测试（带超时，避免某处等输入把任务挂死）
test:
    go test ./... -count=1 -timeout 300s

# golangci-lint（可选，未安装会报错）
lint:
    golangci-lint run ./...

# ── 构建 ─────────────────────────────────────────────

# 构建当前平台二进制（含 version/commit/构建时间）；bin/ 为构建产物目录，
# 安装目录由 install.sh 按「已在 PATH 且可写」自动选择，与此无关
build:
    mkdir -p bin
    go build -ldflags "{{ldflags}}" -o bin/btab ./cmd/btab

# 交叉编译 mac/linux/windows × amd64/arm64（CGO=0，无需 C 工具链；
# 建议在 mac/linux 上执行，Windows 下请用 Git Bash）
build-all:
    mkdir -p dist
    GOOS=darwin  GOARCH=amd64 go build -ldflags "{{ldflags}}" -o dist/btab-darwin-amd64       ./cmd/btab
    GOOS=darwin  GOARCH=arm64 go build -ldflags "{{ldflags}}" -o dist/btab-darwin-arm64       ./cmd/btab
    GOOS=linux   GOARCH=amd64 go build -ldflags "{{ldflags}}" -o dist/btab-linux-amd64        ./cmd/btab
    GOOS=linux   GOARCH=arm64 go build -ldflags "{{ldflags}}" -o dist/btab-linux-arm64        ./cmd/btab
    GOOS=windows GOARCH=amd64 go build -ldflags "{{ldflags}}" -o dist/btab-windows-amd64.exe  ./cmd/btab
    GOOS=windows GOARCH=arm64 go build -ldflags "{{ldflags}}" -o dist/btab-windows-arm64.exe  ./cmd/btab

# 构建 Windows 二进制（供 install-windows）
build-windows:
    mkdir -p bin
    GOOS=windows go build -ldflags "{{ldflags}}" -o bin/btab.exe ./cmd/btab

# 本地运行
run:
    go run ./cmd/btab

# ── 安装 ─────────────────────────────────────────────

# 安装 btab 到系统 PATH（os: mac|linux|windows；缺省自动探测当前平台）。
# 已安装过会提示旧版本并覆盖升级。安装目录自动选择「已在 PATH 中且可写」的
# 目录（mac: /opt/homebrew/bin → ~/.local/bin → /usr/local/bin；
# linux: ~/.local/bin → ~/bin → /usr/local/bin），可用 BTAB_INSTALL_DIR 覆盖。
install-os os=`bash scripts/detect-os.sh`:
    @just install-{{os}}

# 安装到 macOS 全局 PATH（自动选择可写目录）
install-mac: build
    @bash scripts/install.sh mac

# 安装到 Linux 全局 PATH（自动选择可写目录）
install-linux: build
    @bash scripts/install.sh linux

# 安装到 Windows 用户 PATH（%USERPROFILE%\.local\bin，自动加入用户 PATH）
install-windows: build-windows
    @powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/install.ps1

# ── 发布（P2，需 goreleaser）────────────────────────

release:
    goreleaser release --clean

# ── git ──────────────────────────────────────────────

# fetch all remotes
fetch:
    git fetch --all --prune

# pull from origin
pull:
    git pull origin $(git branch --show-current)

# push to origin
push-origin:
    git push origin $(git branch --show-current)

# push to gitcode
push-gitcode:
    git push gitcode $(git branch --show-current)

# push to gitee
push-gitee:
    git push gitee $(git branch --show-current)

# push to all remotes (origin, gitcode, gitee)
push-all:
    just push-origin
    just push-gitcode
    just push-gitee

alias p := push-origin
alias f := fetch
