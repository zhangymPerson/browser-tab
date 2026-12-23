# https://just.systems

set shell := ["bash", "-uc"]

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

# 单元测试
test:
    go test ./... -count=1

# golangci-lint（可选，未安装会报错）
lint:
    golangci-lint run ./...

# ── 构建 ─────────────────────────────────────────────

# 构建当前平台二进制
build:
    mkdir -p bin
    go build -o bin/btab ./cmd/btab

# 交叉编译 mac/linux/windows × amd64/arm64（CGO=0，无需 C 工具链；
# 建议在 mac/linux 上执行，Windows 下请用 Git Bash）
build-all:
    mkdir -p dist
    GOOS=darwin  GOARCH=amd64 go build -o dist/btab-darwin-amd64       ./cmd/btab
    GOOS=darwin  GOARCH=arm64 go build -o dist/btab-darwin-arm64       ./cmd/btab
    GOOS=linux   GOARCH=amd64 go build -o dist/btab-linux-amd64        ./cmd/btab
    GOOS=linux   GOARCH=arm64 go build -o dist/btab-linux-arm64        ./cmd/btab
    GOOS=windows GOARCH=amd64 go build -o dist/btab-windows-amd64.exe  ./cmd/btab
    GOOS=windows GOARCH=arm64 go build -o dist/btab-windows-arm64.exe  ./cmd/btab

# 本地运行
run:
    go run ./cmd/btab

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
