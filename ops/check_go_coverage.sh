#!/usr/bin/env bash
# ============================================================
# Go 覆盖率棘轮（v1.13，P1-7）
#
# 用法（在仓库根或 backend 目录均可）：
#   bash ops/check_go_coverage.sh [--update] [coverage.out]
#   # 默认读取 backend/coverage.out；--update 将基线提升到当前值（禁止下调）
#
# 规则：当前总语句覆盖率不得低于 ops/go-coverage-baseline.txt 记录的基线
#      （向下容忍 0.05 个百分点，覆盖 1 位小数四舍五入的抖动）。
#      覆盖率只升不降：下降直接失败；上升时提示运行 --update 刷新基线。
# ============================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASELINE_FILE="$ROOT/ops/go-coverage-baseline.txt"
UPDATE=0
PROFILE=""

for arg in "$@"; do
  case "$arg" in
    --update) UPDATE=1 ;;
    -h|--help) sed -n '2,13p' "$0"; exit 0 ;;
    *) PROFILE="$arg" ;;
  esac
done

if [ -z "$PROFILE" ]; then
  PROFILE="$ROOT/backend/coverage.out"
fi
if [ ! -f "$PROFILE" ]; then
  echo "找不到覆盖率文件：$PROFILE（请先运行 go test ./... -coverprofile=coverage.out）" >&2
  exit 2
fi

# coverprofile 每行：file:start,end numStmt count（首行是 mode: ...）。
current=$(awk '
  NR == 1 { next }
  NF >= 3 {
    total += $2
    if ($3 + 0 > 0) covered += $2
  }
  END {
    if (total <= 0) { printf "0.0"; exit }
    printf "%.1f", covered * 100 / total
  }
' "$PROFILE")

if [ ! -f "$BASELINE_FILE" ]; then
  printf '%s\n' "$current" > "$BASELINE_FILE"
  echo "已创建覆盖率基线：${current}%（$BASELINE_FILE）"
  exit 0
fi
baseline=$(tr -d ' \r\n' < "$BASELINE_FILE")

if [ "$UPDATE" = "1" ]; then
  if awk -v cur="$current" -v base="$baseline" 'BEGIN { exit !(cur + 0.05 >= base) }'; then
    printf '%s\n' "$current" > "$BASELINE_FILE"
    echo "覆盖率基线已更新：${baseline}% -> ${current}%"
    exit 0
  fi
  echo "拒绝下调覆盖率基线：当前 ${current}% 低于基线 ${baseline}%（先补齐测试再 --update）" >&2
  exit 1
fi

if awk -v cur="$current" -v base="$baseline" 'BEGIN { exit !(cur + 0.05 >= base) }'; then
  echo "PASS Go 覆盖率棘轮：当前 ${current}% ≥ 基线 ${baseline}%"
  if awk -v cur="$current" -v base="$baseline" 'BEGIN { exit !(cur > base + 0.05) }'; then
    echo "提示：覆盖率高于基线，可运行 bash ops/check_go_coverage.sh --update 刷新基线"
  fi
  exit 0
fi

echo "FAIL Go 覆盖率下降：当前 ${current}% 低于基线 ${baseline}%（新增代码请补单测；覆盖率只升不降）" >&2
exit 1
