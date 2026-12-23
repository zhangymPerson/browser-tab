#!/usr/bin/env bash
# Detect the current platform for `just install-os` (default os arg).
# Works in Git Bash on Windows too.
set -euo pipefail

case "$(uname -s)" in
  Darwin)          echo mac ;;
  Linux)           echo linux ;;
  MINGW*|MSYS*|CYGWIN*) echo windows ;;
  *)               echo linux ;;
esac
