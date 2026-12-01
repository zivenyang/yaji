#!/usr/bin/env bash
# 夹具内的示例可执行文件（平台永不执行包脚本，仅用于文件清单/权限校验）。
set -euo pipefail
input="${1:?用法: convert.sh <file>}"
printf 'converted: %s\n' "$input"
