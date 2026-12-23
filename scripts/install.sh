#!/usr/bin/env bash
# Install the freshly built bin/btab into a global PATH directory.
# Usage: install.sh <mac|linux>
#
# Environment:
#   BTAB_INSTALL_DIR   override the install directory (also used by tests)
set -euo pipefail

OS="${1:?usage: install.sh <mac|linux>}"
SRC="bin/btab"

case "$OS" in
  mac)
    [ "$(uname -s)" = "Darwin" ] || { echo "install-mac 只能在 macOS 上运行（当前: $(uname -s)）" >&2; exit 1; }
    INSTALL_DIR="${BTAB_INSTALL_DIR:-/usr/local/bin}"
    ;;
  linux)
    [ "$(uname -s)" = "Linux" ] || { echo "install-linux 只能在 Linux 上运行（当前: $(uname -s)）" >&2; exit 1; }
    if [ -z "${BTAB_INSTALL_DIR:-}" ]; then
      if case ":$PATH:" in *":$HOME/.local/bin:"*) true;; *) false;; esac; then
        INSTALL_DIR="$HOME/.local/bin"
      else
        INSTALL_DIR="/usr/local/bin"
      fi
    else
      INSTALL_DIR="$BTAB_INSTALL_DIR"
    fi
    ;;
  *)
    echo "未知系统: $OS（支持 mac|linux）" >&2
    exit 1
    ;;
esac

[ -f "$SRC" ] || { echo "未找到 $SRC，请先构建（just build）" >&2; exit 1; }
mkdir -p "$INSTALL_DIR"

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

if ! case ":$PATH:" in *":$INSTALL_DIR:"*) true;; *) false;; esac; then
  echo "提示: $INSTALL_DIR 不在当前 PATH 中，请把它加入 PATH 后即可全局使用 btab" >&2
fi
