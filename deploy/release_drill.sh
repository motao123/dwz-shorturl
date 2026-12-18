#!/usr/bin/env bash
# ============================================================
# 发布脚本演练（P3-6）：在临时 git 仓库里跑 deploy/release.sh
#
# 为什么需要它：release.sh 的校验逻辑都是"对着远端说话"的
# （三远端 ls-remote、annotated tag 解引用、GitHub Release），
# 没有演练就只能等真的发版那天才发现判断写错了 —— 而发版那天
# 出错代价最高。这里用纯本地裸仓库 + 假 gh 复现全部场景：
#   1) 三个远端 master / annotated tag / ^{} commit 完全一致 → 通过
#   2) 某个远端 tag 缺 ^{} 解引用（轻量 tag）    → 非零退出
#   3) 某个远端 master 落后                       → 非零退出
#   4) tag 与 frontend/package.json 版本不一致     → 非零退出
#   5) CHANGELOG 缺该版本段落                     → 非零退出
#   6) 无 gh CLI 时 dry-run 只打印计划             → 退出码 0
#   7) 有 gh CLI 时 dry-run 不产生任何写入         → 退出码 0
#   8) 正式执行时 Release 已存在 → 走 edit 而非 create
#
# 用法：bash deploy/release_drill.sh
# 退出码：0 全部场景符合预期；1 有场景不符
# ============================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RELEASE="$ROOT/deploy/release.sh"
[ -f "$RELEASE" ] || { echo "[ERR] 缺少 $RELEASE" >&2; exit 1; }

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

VERSION="1.2.3"
TAG="v$VERSION"
PASS=0
FAIL=0

ok()   { PASS=$((PASS + 1)); printf '  \033[1;32mPASS\033[0m %s\n' "$*"; }
bad()  { FAIL=$((FAIL + 1)); printf '  \033[1;31mFAIL\033[0m %s\n' "$*"; }
heady(){ printf '\n\033[1;34m==\033[0m %s\n' "$*"; }

gitc() { # 关掉本机可能存在的 commit 签名（演练仓库与签名无关）
  git -c user.name=drill -c user.email=drill@example.invalid -c commit.gpgsign=false "$@"
}

# ------------------------------------------------------------
# 搭一个"待发布"的仓库：三个远端（cnb/github/gitee 各一个裸仓库）+ 工作副本
# ------------------------------------------------------------
make_fixture() { # $1 = 场景目录名；echo 出工作副本路径
  local dir="$WORK/$1"
  mkdir -p "$dir"/{cnb.git,github.git,gitee.git,work}
  local w="$dir/work"
  # -b master：裸仓库的 HEAD 必须指向 master，否则 clone 出来的默认分支取决于
  # 本机 init.defaultBranch（main/trunk 都会让后续 checkout 失败）。
  git init -q --bare -b master "$dir/cnb.git"
  git init -q --bare -b master "$dir/github.git"
  git init -q --bare -b master "$dir/gitee.git"
  git init -q -b master "$w" 
  git -C "$w" remote add cnb "$dir/cnb.git"
  git -C "$w" remote add github "$dir/github.git"
  git -C "$w" remote add gitee "$dir/gitee.git"

  mkdir -p "$w/frontend"
  printf '{\n  "name": "drill",\n  "version": "%s"\n}\n' "$VERSION" > "$w/frontend/package.json"
  printf '{\n  "info": {\n    "title": "drill",\n    "version": "%s"\n  },\n  "openapi": "3.0.3"\n}\n' \
    "$VERSION" > "$w/openapi.json"
  cat > "$w/CHANGELOG.md" <<CHLOG
# 更新日志

## $TAG — 2026-01-01

### 功能
- 演练用的发布说明。

## v1.2.2 — 2025-12-01

### 功能
- 上一个版本。
CHLOG
  git -C "$w" add -A
  gitc -C "$w" commit -qm "init"
  gitc -C "$w" tag -a "$TAG" -m "release $TAG"
  git -C "$w" push -q cnb master "$TAG"
  git -C "$w" push -q github master "$TAG"
  git -C "$w" push -q gitee master "$TAG"
  printf '%s' "$w"
}

# 只含脚本真正需要的工具的 PATH：用来模拟"本机没有 gh"（GitHub runner 上是
# 预装 /usr/bin/gh 的，单纯清空 PATH 或改 PATH 顺序都甩不掉它）。
make_min_bin() {
  local b="$1" t src
  mkdir -p "$b"
  for t in bash git sed awk grep head tr wc mktemp rm mkdir cp cat sort dirname chmod; do
    src="$(command -v "$t" 2>/dev/null || true)"
    [ -n "$src" ] && ln -sf "$src" "$b/$t"
  done
  return 0
}

# 假 gh：把每次调用记进日志文件，并按 $FAKE_GH_EXISTING 决定 release view 的结果
make_fake_gh() { # $1 = 目录（要加进 PATH 前置）
  local bin="$1"
  mkdir -p "$bin"
  cat > "$bin/gh" <<'FAKEGH'
#!/usr/bin/env bash
echo "gh $*" >> "$FAKE_GH_LOG"
case "$1" in
  run)      echo "" ;;                                  # 无 CI 运行记录
  release)
    case "$2" in
      view)   [ "${FAKE_GH_EXISTING:-0}" = 1 ] && exit 0 || exit 1 ;;
      create|edit) exit 0 ;;
    esac ;;
esac
exit 0
FAKEGH
  chmod +x "$bin/gh"
}

run_release() { # $1 = 工作副本路径；其余 = 传给 release.sh 的参数
  local w="$1"; shift
  # release.sh 以自身位置定位仓库根（$ROOT），演练时用副本替换掉那行
  # 指向真实仓库的 ROOT 推导，从而让它操作临时仓库。
  # 被测脚本的副本放在临时目录里（不能写进被测仓库：
  # 那会让"dry-run 不修改工作区"的断言误报）。
  local scratch
  scratch="$(mktemp "$WORK/release-under-test-XXXX.sh")"
  sed -e "s|^ROOT=.*|ROOT=\"$w\"|" "$RELEASE" > "$scratch"
  chmod +x "$scratch"
  # 演练的远端是本地裸仓库（路径里没有 cnb.cool / github.com / gitee.com），
  # 所以按域名自动识别必然找不到 —— 这里走脚本支持的显式覆盖路径。
  # FAKE_GITEE 可置空以模拟"没配 gitee 远端"。
  DWZ_REMOTE_CNB=cnb DWZ_REMOTE_GITHUB=github DWZ_REMOTE_GITEE="${FAKE_GITEE-gitee}" \
    bash "$scratch" "$@"
}

# 「没配 gitee 远端」的变体：局部变量置空，run_release 走 ${FAKE_GITEE-gitee}
run_release_no_gitee() {
  local FAKE_GITEE=""
  run_release "$@"
}

# ------------------------------------------------------------
heady "1) 三远端一致 → dry-run 通过"
w1="$(make_fixture ok)"
if out="$(run_release "$w1" --dry-run --skip-ci 2>&1)"; then ok "退出码 0"; else bad "退出码非零"; printf '%s\n' "$out"; fi
case "$out" in *"全部校验通过"*) ok "摘要报通过";; *) bad "摘要未报通过"; printf '%s\n' "$out";; esac
case "$out" in *"远端 tag $TAG 不是 annotated"*) bad "误判 annotated tag";; *) ok "annotated tag 识别正确";; esac

# 每个远端都被核验到（3 份 master=... 回显）
n="$(printf '%s\n' "$out" | grep -c '^    \(cnb\|github\|gitee\): master=' || true)"
[ "$n" = 3 ] && ok "三个远端各核验一次" || { bad "只核验了 $n 个远端"; printf '%s\n' "$out"; }

# ------------------------------------------------------------
heady "2) 某远端是轻量 tag（缺 ^{} 解引用）→ 非零退出"
w2="$(make_fixture lightweight)"
git -C "$w2" push -q --delete gitee "refs/tags/$TAG"
# 用一个独立副本重建"轻量 tag"并只推到 gitee：本地仍是 annotated tag，
# 于是失败只可能来自远端核验（正是本场景要断言的点）。
lw="$WORK/lw-clone-$TAG"
git clone -q "$WORK/lightweight/gitee.git" "$lw" 2>/dev/null || {
  git init -q "$lw"; git -C "$lw" remote add origin "$WORK/lightweight/gitee.git"
}
git -C "$lw" fetch -q origin master
git -C "$lw" checkout -q master 2>/dev/null || git -C "$lw" checkout -q -b master FETCH_HEAD
git -C "$lw" tag "$TAG"
git -C "$lw" push -q origin "refs/tags/$TAG"
if out="$(run_release "$w2" --dry-run --skip-ci 2>&1)"; then
  bad "轻量 tag 未判失败"; printf '%s\n' "$out"
else
  ok "非零退出"
  case "$out" in *"不是 annotated tag"*) ok "错误信息点明 annotated tag";; *) bad "错误信息不明确"; printf '%s\n' "$out";; esac
fi

# ------------------------------------------------------------
heady "3) 某远端 master 落后 → 非零退出"
w3="$(make_fixture behind)"
git -C "$w3" checkout -q -b other
echo x >> "$w3/README"
git -C "$w3" add -A
gitc -C "$w3" commit -qm "ahead"
git -C "$w3" push -q cnb other:master
if out="$(run_release "$w3" --dry-run --skip-ci 2>&1)"; then
  bad "master 漂移未判失败"; printf '%s\n' "$out"
else
  ok "非零退出"
  case "$out" in *"master 与 cnb 不一致"*) ok "错误信息点明 master 不一致";; *) bad "错误信息不明确"; printf '%s\n' "$out";; esac
fi

# ------------------------------------------------------------
heady "4) tag 与 package.json 版本不一致 → 非零退出"
w4="$(make_fixture mismatch)"
run_release "$w4" --dry-run --skip-ci --tag=v9.9.9 >/dev/null 2>&1 \
  && bad "版本不一致未判失败" || ok "非零退出"
if out="$(run_release "$w4" --dry-run --skip-ci --tag=v9.9.9 2>&1)"; then :; fi
case "$out" in *"与版本号 v$VERSION 不一致"*) ok "错误信息点明版本不一致";; *) bad "错误信息不明确"; printf '%s\n' "$out";; esac

# ------------------------------------------------------------
heady "5) CHANGELOG 缺该版本段落 → 非零退出"
w5="$(make_fixture no-changelog)"
sed -i "s/^## $TAG — .*$/## v0.0.1 — 2026-01-01/" "$w5/CHANGELOG.md"
git -C "$w5" add -A
gitc -C "$w5" commit -qm "drop section"
if out="$(run_release "$w5" --dry-run --skip-ci 2>&1)"; then
  bad "缺 CHANGELOG 段落未判失败"; printf '%s\n' "$out"
else
  ok "非零退出"
  case "$out" in *"CHANGELOG.md 缺少 $TAG 的版本段落"*) ok "错误信息点明缺段落";; *) bad "错误信息不明确"; printf '%s\n' "$out";; esac
fi

# ------------------------------------------------------------
heady "6) --print-notes 取出该版本段落（CI 工作流取发布说明的入口）"
out="$(run_release "$w1" --print-notes="$TAG" 2>&1)" && ok "退出码 0" || bad "退出码非零"
case "$out" in *"演练用的发布说明"*) ok "段落内容正确";; *) bad "段落内容不对"; printf '%s\n' "$out";; esac
case "$out" in *"上一个版本"*) bad "把下一个版本也带上了";; *) ok "只取该版本段落";; esac

# ------------------------------------------------------------
heady "7) 无 gh CLI 时 dry-run 只打印计划"
FAKE_GH_LOG="$WORK/gh7.log"; : > "$FAKE_GH_LOG"; export FAKE_GH_LOG
make_min_bin "$WORK/nogh"
out="$(PATH="$WORK/nogh" run_release "$w1" --dry-run --skip-ci 2>&1)"; rc=$?
[ "$rc" = 0 ] && ok "退出码 0（无 gh 也能量计划）" || { bad "退出码 $rc"; printf '%s\n' "$out"; }
case "$out" in *"未找到 gh CLI"*) ok "明确标注缺 gh";; *) bad "未标注缺 gh"; printf '%s\n' "$out";; esac

# ------------------------------------------------------------
heady "8) 有 gh CLI 的 dry-run：不产生任何写入"
mkdir -p "$WORK/bin8"; make_fake_gh "$WORK/bin8"
FAKE_GH_LOG="$WORK/gh8.log"; : > "$FAKE_GH_LOG"
FAKE_GH_EXISTING=0 PATH="$WORK/bin8:$PATH" run_release "$w1" --dry-run --skip-ci >/dev/null 2>&1 \
  && ok "退出码 0" || bad "退出码非零"
if grep -qE '^gh release (create|edit) ' "$FAKE_GH_LOG"; then
  bad "dry-run 竟然调用了 gh release create/edit"; cat "$FAKE_GH_LOG"
else
  ok "dry-run 未调用 gh release create/edit"
fi
grep -q '^gh release view' "$FAKE_GH_LOG" && ok "dry-run 只做了只读的 release view" \
  || { bad "dry-run 未检查 Release 是否已存在"; cat "$FAKE_GH_LOG"; }
# dry-run 也不得改工作区（发布说明只落到 mktemp，不留痕迹）
if [ -z "$(git -C "$w1" status --porcelain)" ]; then
  ok "dry-run 未改动工作区"
else
  bad "dry-run 弄脏了工作区"; git -C "$w1" status --porcelain
fi

# ------------------------------------------------------------
heady "9) 正式执行：Release 已存在 → edit（不重复创建）"
FAKE_GH_LOG="$WORK/gh9.log"; : > "$FAKE_GH_LOG"
if FAKE_GH_EXISTING=1 PATH="$WORK/bin8:$PATH" run_release "$w1" --skip-ci; then
  ok "退出码 0"
else
  bad "正式执行失败"
fi
grep -q '^gh release edit ' "$FAKE_GH_LOG" && ok "走 gh release edit" || { bad "没走 edit"; cat "$FAKE_GH_LOG"; }
grep -q '^gh release create ' "$FAKE_GH_LOG" && bad "重复创建了 Release" || ok "没有重复创建"

# ------------------------------------------------------------
heady "10) 正式执行：Release 不存在 → create（带 --notes-file）"
FAKE_GH_LOG="$WORK/gh10.log"; : > "$FAKE_GH_LOG"
if FAKE_GH_EXISTING=0 PATH="$WORK/bin8:$PATH" run_release "$w1" --skip-ci; then
  ok "退出码 0"
else
  bad "正式执行失败"
fi
grep -q '^gh release create .*--notes-file' "$FAKE_GH_LOG" && ok "create 用 --notes-file 带说明" \
  || { bad "create 未用 --notes-file"; cat "$FAKE_GH_LOG"; }

# ------------------------------------------------------------
heady "11) 远端缺失（未配 gitee）→ 跳过并在 --strict 下判失败"
w11="$(make_fixture no-gitee)"
if out="$(run_release_no_gitee "$w11" --dry-run --skip-ci 2>&1)"; then ok "非 strict：跳过并放行"; else bad "非 strict 不该失败"; fi
case "$out" in *"跳过：gitee 远端缺失"*) ok "明确标注跳过原因";; *) bad "未标注跳过原因"; printf '%s\n' "$out";; esac
if run_release_no_gitee "$w11" --dry-run --skip-ci --strict >/dev/null 2>&1; then
  bad "strict 模式应把跳过项算失败"
else
  ok "strict 模式判失败"
fi

# ------------------------------------------------------------
heady "12) 脚本静态检查（bash -n；有 shellcheck 时按 warning 级）"
bash -n "$RELEASE" && ok "bash -n 通过" || bad "bash -n 失败"
if command -v shellcheck >/dev/null 2>&1; then
  shellcheck --severity=warning "$RELEASE" && ok "shellcheck 通过（warning 级）" || bad "shellcheck 有告警"
else
  printf '  \033[1;33mSKIP\033[0m 本机无 shellcheck（CI 的 deploy-gate 会跑）\n'
fi

# ------------------------------------------------------------
echo
if [ "$FAIL" != 0 ]; then
  printf '\033[1;31m发布脚本演练失败：通过 %s 项，失败 %s 项\033[0m\n' "$PASS" "$FAIL" >&2
  exit 1
fi
printf '\033[1;32m发布脚本演练通过：%s 项断言全部符合预期\033[0m\n' "$PASS"
