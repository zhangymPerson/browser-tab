#!/usr/bin/env bash
# Install the freshly built bin/btab into a global PATH directory.
# Usage: install.sh <mac|linux>
#
# 目录选择（安装前先确认目标，而非盲目新建）：
#   1. BTAB_INSTALL_DIR 显式指定 → 使用它（需存在且可写，否则明确报错）
#   2. 自动：从「已加入 PATH 且可写」的候选目录中选第一个
#      mac:   /opt/homebrew/bin  ~/.local/bin  /usr/local/bin
#      linux: ~/.local/bin  ~/bin  /usr/local/bin
#   3. 都不可用 → 报错并给出建议（sudo / BTAB_INSTALL_DIR / 把可写目录加入 PATH）
set -euo pipefail

OS="${1:?usage: install.sh <mac|linux>}"
SRC="bin/btab"

case "$OS" in
  mac)
    [ "$(uname -s)" = "Darwin" ] || { echo "install-mac 只能在 macOS 上运行（当前: $(uname -s)）" >&2; exit 1; }
    CANDIDATES=("/opt/homebrew/bin" "$HOME/.local/bin" "/usr/local/bin")
    ;;
  linux)
    [ "$(uname -s)" = "Linux" ] || { echo "install-linux 只能在 Linux 上运行（当前: $(uname -s)）" >&2; exit 1; }
    CANDIDATES=("$HOME/.local/bin" "$HOME/bin" "/usr/local/bin")
    ;;
  *)
    echo "未知系统: $OS（支持 mac|linux）" >&2
    exit 1
    ;;
esac

[ -f "$SRC" ] || { echo "未找到 $SRC，请先构建（just build）" >&2; exit 1; }

# in_path 判断目录是否已加入 $PATH
in_path() {
  case ":$PATH:" in *":$1:"*) return 0 ;; *) return 1 ;; esac
}

# pick_install_dir 输出选中的安装目录；没有可用的输出空串
pick_install_dir() {
  if [ -n "${BTAB_INSTALL_DIR:-}" ]; then
    printf '%s\n' "$BTAB_INSTALL_DIR"
    return
  fi
  for d in "${CANDIDATES[@]}"; do
    if in_path "$d" && [ -d "$d" ] && [ -w "$d" ]; then
      printf '%s\n' "$d"
      return
    fi
  done
  printf '%s\n' ""
}

INSTALL_DIR="$(pick_install_dir)"
if [ -z "$INSTALL_DIR" ]; then
  echo "找不到可写的 PATH 安装目录（候选: ${CANDIDATES[*]}）" >&2
  echo "请任选其一：" >&2
  echo "  - 把某个可写目录加入 PATH 后重试（如 $HOME/.local/bin）" >&2
  echo "  - export BTAB_INSTALL_DIR=<目录> 指定其他位置并自行加入 PATH" >&2
  echo "  - 接受 root 所有权则用 sudo 安装" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
if [ ! -w "$INSTALL_DIR" ]; then
  echo "$INSTALL_DIR 不可写（macOS 的 /usr/local/bin 通常需要 sudo）" >&2
  echo "建议：export BTAB_INSTALL_DIR=\"\$HOME/.local/bin\" && just install-os" >&2
  exit 1
fi

NEW_VERSION="$("$SRC" version 2>/dev/null || echo "unknown")"
TARGET="$INSTALL_DIR/btab"
if [ -f "$TARGET" ]; then
  OLD_VERSION="$("$TARGET" version 2>/dev/null || echo "unknown")"
  echo "检测到已安装版本: $OLD_VERSION → 升级到 $NEW_VERSION"
else
  echo "未检测到旧版本，全新安装 $NEW_VERSION"
fi

cp "$SRC" "$TARGET"
chmod +x "$TARGET"
echo "已安装: $TARGET ($NEW_VERSION)"

if ! in_path "$INSTALL_DIR"; then
  echo "提示: $INSTALL_DIR 不在当前 PATH 中，请把它加入 PATH 后即可全局使用 btab" >&2
fi
